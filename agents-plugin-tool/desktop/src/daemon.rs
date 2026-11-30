use std::{
    cmp::Ordering,
    io::{Read, Write},
    path::{Path, PathBuf},
    process::{Command, Stdio},
    sync::mpsc,
    thread,
    time::{Duration, Instant},
};

use serde_json::Value;

use crate::{
    daemon_package::{Candidate, DaemonPackageError, Staged},
    diagnostics::{Diagnostics, LkgState, STDERR_TAIL},
    endpoint::{self, Daemon},
    lkg::{self, Floor},
    python,
};

const PYTHON_REQUIRED: &str = "Python 3 is required";
const STAGING_FAILED: &str = "Could not prepare the replacement daemon. Retry later.";
const VERSION_UNKNOWN: &str =
    "Cannot determine the daemon version. Update the plugin before retrying.";
const NEWER_RUNNING: &str =
    "The running daemon is newer than this app. Update Werkschaft before retrying.";
const REPLACEMENT_FAILED: &str =
    "No healthy replacement was found. Keeping the current connection.";
const HEALTH_UNCERTAIN: &str = "Could not recheck the daemon after staging. Retry later.";
const PACKAGE_REJECTED: &str = "Werkschaft could not start the bundled daemon";
const NOT_HEALTHY: &str = "Dashboard did not become healthy. Retry to reconnect.";
const START_FAILED: &str = "Could not start the dashboard daemon. Retry to reconnect.";

#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Intent {
    Connect,
    Recover,
    Replace,
}

#[derive(Debug)]
pub struct ConnectionError {
    pub reason: &'static str,
    pub python_required: bool,
    /// What the recovery page shows for a failed start.
    pub diagnostics: Option<Box<Diagnostics>>,
}

impl From<&'static str> for ConnectionError {
    fn from(reason: &'static str) -> Self {
        Self {
            reason,
            python_required: false,
            diagnostics: None,
        }
    }
}

pub struct ConnectionResult {
    pub daemon: Daemon,
    pub refusal: Option<&'static str>,
    /// Set when the bundled daemon failed and a last-known-good stage is
    /// serving instead; `lkg_version` names it.
    pub fallback: Option<Box<Diagnostics>>,
}

impl From<Daemon> for ConnectionResult {
    fn from(daemon: Daemon) -> Self {
        Self {
            daemon,
            refusal: None,
            fallback: None,
        }
    }
}

fn refuse(daemon: Daemon, reason: &'static str) -> ConnectionResult {
    ConnectionResult {
        daemon,
        refusal: Some(reason),
        fallback: None,
    }
}

/// Matches `wsdashboard.DefaultStartWait` (`SuccessorLockWait` 30s + 15s).
const START_WAIT_SECS: u64 = 45;
const START_WAIT_ARG: &str = "45s";
/// Exceeds `daemonStartWithEnsure`'s `2 * DefaultStartWait + startWait` (135s)
/// with a small margin so the Go starter exits cleanly and reports diagnostics.
const STARTER_TIMEOUT: Duration = Duration::from_secs(2 * START_WAIT_SECS + START_WAIT_SECS + 5);

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct CandidateInfo {
    pub version: String,
    pub build_time: i64,
    pub content_hash: String,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
struct ParsedVersion<'a> {
    core: [u64; 3],
    pre: Option<&'a str>,
}

impl Ord for ParsedVersion<'_> {
    fn cmp(&self, other: &Self) -> Ordering {
        self.core
            .cmp(&other.core)
            .then_with(|| compare_prerelease(self.pre, other.pre))
    }
}

impl PartialOrd for ParsedVersion<'_> {
    fn partial_cmp(&self, other: &Self) -> Option<Ordering> {
        Some(self.cmp(other))
    }
}

fn valid_dot_identifiers(s: &str) -> bool {
    !s.is_empty()
        && s.split('.').all(|part| {
            !part.is_empty()
                && part
                    .bytes()
                    .all(|byte| byte.is_ascii_alphanumeric() || byte == b'-')
        })
}

fn compare_numeric_identifiers(a: &str, b: &str) -> Ordering {
    let a = a.trim_start_matches('0');
    let b = b.trim_start_matches('0');
    a.len().cmp(&b.len()).then_with(|| a.cmp(b))
}

fn compare_prerelease(a: Option<&str>, b: Option<&str>) -> Ordering {
    match (a, b) {
        (None, None) => Ordering::Equal,
        (None, Some(_)) => Ordering::Greater,
        (Some(_), None) => Ordering::Less,
        (Some(a), Some(b)) => {
            if a == b {
                return Ordering::Equal;
            }
            let mut ai = a.split('.');
            let mut bi = b.split('.');
            loop {
                match (ai.next(), bi.next()) {
                    (None, None) => return Ordering::Equal,
                    (None, Some(_)) => return Ordering::Less,
                    (Some(_), None) => return Ordering::Greater,
                    (Some(x), Some(y)) if x == y => continue,
                    (Some(x), Some(y)) => {
                        let x_num = x.bytes().all(|b| b.is_ascii_digit());
                        let y_num = y.bytes().all(|b| b.is_ascii_digit());
                        let ord = match (x_num, y_num) {
                            (true, true) => compare_numeric_identifiers(x, y),
                            (true, false) => Ordering::Less,
                            (false, true) => Ordering::Greater,
                            (false, false) => x.cmp(y),
                        };
                        if ord != Ordering::Equal {
                            return ord;
                        }
                    }
                }
            }
        }
    }
}

fn parse_version(version: &str) -> Option<ParsedVersion<'_>> {
    let version = version.trim();
    let version = version.strip_prefix('v').unwrap_or(version);
    let version = match version.split_once('+') {
        Some((base, build)) if valid_dot_identifiers(build) => base,
        Some(_) => return None,
        None => version,
    };
    let (core, pre) = match version.split_once('-') {
        Some((core, suffix)) if valid_dot_identifiers(suffix) => (core, Some(suffix)),
        Some(_) => return None,
        None => (version, None),
    };
    let mut parts = core.split('.');
    let mut numeric = [0; 3];
    for number in &mut numeric {
        let part = parts.next()?;
        if part.is_empty() || !part.bytes().all(|byte| byte.is_ascii_digit()) {
            return None;
        }
        *number = part.parse().ok()?;
        if *number > (1 << 53) - 1 {
            return None;
        }
    }
    parts
        .next()
        .is_none()
        .then_some(ParsedVersion { core: numeric, pre })
}

pub(crate) fn compare_daemon_versions(a: &str, b: &str) -> Option<Ordering> {
    Some(parse_version(a)?.cmp(&parse_version(b)?))
}

pub(crate) fn version_core(version: &str) -> Option<[u64; 3]> {
    parse_version(version).map(|parsed| parsed.core)
}

fn replacement(
    candidate: &CandidateInfo,
    running_version: &str,
    running_build_time: i64,
    running_content_hash: &str,
    intent: Intent,
) -> Result<bool, &'static str> {
    let cand = parse_version(&candidate.version).ok_or(VERSION_UNKNOWN)?;
    let running = parse_version(running_version).ok_or(VERSION_UNKNOWN)?;
    match cand.cmp(&running) {
        Ordering::Greater => Ok(true),
        Ordering::Equal => {
            if intent == Intent::Replace {
                Ok(true)
            } else if !candidate.content_hash.is_empty()
                && !running_content_hash.is_empty()
                && candidate
                    .content_hash
                    .eq_ignore_ascii_case(running_content_hash)
            {
                Ok(false)
            } else {
                Ok(candidate.build_time > 0
                    && running_build_time > 0
                    && candidate.build_time > running_build_time)
            }
        }
        Ordering::Less if intent == Intent::Replace => Err(NEWER_RUNNING),
        Ordering::Less => Ok(false),
    }
}

pub fn connect(
    resource_root: Result<PathBuf, &'static str>,
    user_data: Result<PathBuf, &'static str>,
    intent: Intent,
) -> Result<ConnectionResult, ConnectionError> {
    connect_with(
        &NativeLifecycle {
            cache: endpoint::active_cache_root()?,
            resource_root,
            user_data,
        },
        intent,
    )
}

/// One starter run.
#[derive(Debug, Default)]
pub struct Launch {
    /// A starter process existed (so a stage may be in use).
    pub spawned: bool,
    /// The starter reported success.
    pub started: bool,
    pub exit_code: Option<i32>,
    /// The tail of the starter's stderr, at most [`STDERR_TAIL`] bytes.
    pub stderr: Vec<u8>,
}

/// A launched stage's identity.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct StageRef {
    /// The `daemon-<rand>` directory name.
    pub name: String,
    pub version: [u64; 3],
    pub binary_sha256: String,
}

trait Lifecycle {
    type Package;
    /// A stage owns its copy: dropping it unlaunched removes the copy, and
    /// launch takes it for good before any process can reference it.
    type Staged;
    fn discover(&self) -> Option<Daemon>;
    fn select(&self) -> Result<(Self::Package, CandidateInfo), DaemonPackageError>;
    /// The version the bundled package declares, for a rejection's diagnostic.
    fn bundled_version(&self) -> Option<String>;
    fn stage(&self, package: &Self::Package) -> Result<Self::Staged, &'static str>;
    fn python_available(&self) -> bool;
    fn still_healthy(&self, daemon: &Daemon) -> bool;
    /// The stage's identity, read before launch takes it.
    fn stage_ref(&self, staged: &Self::Staged) -> Option<StageRef>;
    fn launch(&self, staged: Self::Staged, identity: &Value, replace: bool) -> Launch;
    fn settle(&self) -> Option<Daemon>;
    /// Whether `daemon` is `stage`'s own process: its version and the
    /// singleton's last-running-executable digest both match the stage.
    fn became(&self, daemon: &Daemon, stage: &StageRef) -> bool;
    /// Records a health-verified stage as last known good.
    fn record(&self, stage: &StageRef, daemon: &Daemon);
    fn floor(&self) -> Floor;
    /// The recorded last-known-good stages, newest first.
    fn recorded(&self) -> Vec<lkg::Entry>;
    /// Revalidates a recorded stage where it is, without copying it.
    fn reopen(&self, entry: &lkg::Entry) -> Result<Self::Package, DaemonPackageError>;
    /// Starts a revalidated stage where it is, as a start with no daemon.
    fn launch_kept(&self, package: &Self::Package) -> Launch;
    /// Removes stale stages, keeping the one just launched and the running
    /// daemon's.
    fn collect(&self, launched: Option<&str>, running: Option<&Daemon>);
}

struct NativeLifecycle {
    cache: PathBuf,
    resource_root: Result<PathBuf, &'static str>,
    user_data: Result<PathBuf, &'static str>,
}

impl NativeLifecycle {
    fn development() -> Option<PathBuf> {
        std::env::var_os("WERKSCHAFT_DAEMON_ROOT")
            .filter(|path| !path.is_empty())
            .map(PathBuf::from)
    }

    fn stages(&self) -> Option<PathBuf> {
        let stages = self.user_data.as_ref().ok()?.join("daemon-stages");
        // Stages are created under the canonical container.
        Some(std::fs::canonicalize(&stages).unwrap_or(stages))
    }

    fn dashboard(&self) -> PathBuf {
        self.cache.join("dashboard")
    }
}

impl Lifecycle for NativeLifecycle {
    type Package = Candidate;
    type Staged = Staged;

    fn discover(&self) -> Option<Daemon> {
        endpoint::discover_at(&self.cache).ok()
    }

    fn select(&self) -> Result<(Candidate, CandidateInfo), DaemonPackageError> {
        let root = self
            .resource_root
            .as_ref()
            .map_err(|error| DaemonPackageError::Unavailable(*error))?;
        let development = Self::development();
        let candidate = Candidate::select(&root.join("daemon"), development.as_deref())?;
        let info = CandidateInfo {
            version: candidate.version_text.clone(),
            build_time: candidate.build_time,
            content_hash: candidate.binary_sha256().unwrap_or_default(),
        };
        Ok((candidate, info))
    }

    fn bundled_version(&self) -> Option<String> {
        let root = match Self::development() {
            Some(root) => root,
            None => self.resource_root.as_ref().ok()?.join("daemon"),
        };
        Candidate::declared_version(&root)
    }

    fn stage(&self, candidate: &Candidate) -> Result<Staged, &'static str> {
        let data = self.user_data.as_ref().map_err(|error| *error)?;
        let resources = self.resource_root.as_ref().map_err(|error| *error)?;
        candidate.stage(data, package_boundary(resources))
    }

    fn python_available(&self) -> bool {
        python::available()
    }

    fn still_healthy(&self, daemon: &Daemon) -> bool {
        daemon.is_healthy()
    }

    fn stage_ref(&self, staged: &Staged) -> Option<StageRef> {
        let candidate = staged.candidate();
        Some(StageRef {
            name: candidate.stage_name()?,
            version: candidate.version,
            binary_sha256: candidate.binary_sha256()?,
        })
    }

    fn launch(&self, staged: Staged, identity: &Value, replace: bool) -> Launch {
        launch(staged, &self.cache, identity, replace)
    }

    fn settle(&self) -> Option<Daemon> {
        let deadline = Instant::now() + Duration::from_secs(15);
        loop {
            let daemon = self.discover();
            if daemon.is_some() || Instant::now() >= deadline {
                return daemon;
            }
            thread::sleep(Duration::from_millis(200));
        }
    }

    fn became(&self, daemon: &Daemon, stage: &StageRef) -> bool {
        version_core(&daemon.version) == Some(stage.version)
            && lkg::running_sha(&self.dashboard())
                .is_some_and(|sha| sha.eq_ignore_ascii_case(&stage.binary_sha256))
    }

    fn record(&self, stage: &StageRef, daemon: &Daemon) {
        let Some(stages) = self.stages() else { return };
        let entry = lkg::Entry {
            stage: stage.name.clone(),
            version: daemon.version.clone(),
            binary_sha256: stage.binary_sha256.clone(),
            verified_at: lkg::now(),
        };
        match lkg::record(&stages, entry) {
            Ok(true) => crate::shell_log!(
                "Recorded stage {} (v{}) as last known good",
                stage.name,
                daemon.version
            ),
            Ok(false) => (),
            Err(error) => crate::shell_log!("Could not record the last known good stage: {error}"),
        }
    }

    fn floor(&self) -> Floor {
        Floor::read(&self.dashboard())
    }

    fn recorded(&self) -> Vec<lkg::Entry> {
        self.stages()
            .map(|stages| lkg::load(&stages))
            .unwrap_or_default()
    }

    fn reopen(&self, entry: &lkg::Entry) -> Result<Candidate, DaemonPackageError> {
        let stages = self
            .stages()
            .ok_or(DaemonPackageError::Unavailable("Could not locate user data"))?;
        Candidate::reopen(&stages.join(&entry.stage), &entry.binary_sha256)
    }

    fn launch_kept(&self, candidate: &Candidate) -> Launch {
        launch_candidate(candidate, &mut || (), &self.cache, &Value::Null, false)
    }

    fn collect(&self, launched: Option<&str>, running: Option<&Daemon>) {
        let Some(stages) = self.stages() else { return };
        let running_sha = lkg::running_sha(&self.dashboard());
        lkg::collect(
            &stages,
            &lkg::Protect {
                running_sha: running_sha.as_deref(),
                running_version: running.map(|daemon| daemon.version.as_str()),
                launched,
            },
        );
    }
}

fn connect_with(
    lifecycle: &impl Lifecycle,
    intent: Intent,
) -> Result<ConnectionResult, ConnectionError> {
    let mut running = lifecycle.discover();
    if intent == Intent::Recover {
        if let Some(daemon) = running {
            return Ok(daemon.into());
        }
    }
    if running.is_none() && !lifecycle.python_available() {
        return Err(ConnectionError {
            reason: PYTHON_REQUIRED,
            python_required: true,
            diagnostics: None,
        });
    }
    let (selected, candidate) = match (lifecycle.select(), running.as_ref()) {
        (Ok(candidate), _) => candidate,
        (Err(_), Some(daemon)) => {
            return Ok(if intent == Intent::Replace {
                refuse(
                    daemon.clone(),
                    "Cannot select the replacement daemon. Keeping the current connection.",
                )
            } else {
                daemon.clone().into()
            });
        }
        (Err(error), None) => {
            crate::shell_log!("The bundled daemon package was rejected: {error}");
            let mut diagnostics = Diagnostics::reason(PACKAGE_REJECTED);
            diagnostics.variant = Some(error.variant().to_owned());
            diagnostics.tree = error.tree().map(str::to_owned);
            diagnostics.path = error.path();
            diagnostics.detail = Some(error.to_string());
            diagnostics.bundled_version = lifecycle.bundled_version();
            return fall_back(lifecycle, PACKAGE_REJECTED, diagnostics, None);
        }
    };
    let mut identity = if let Some(daemon) = &running {
        match replacement(
            &candidate,
            &daemon.version,
            daemon.build_time,
            &daemon.content_hash,
            intent,
        ) {
            Ok(false) => return Ok(daemon.clone().into()),
            Err(reason) => return Ok(refuse(daemon.clone(), reason)),
            Ok(true) => match daemon.predecessor() {
                Ok(identity) => identity,
                Err(_) => {
                    return Ok(refuse(
                        daemon.clone(),
                        "Cannot authenticate the replacement. Keeping the current connection.",
                    ));
                }
            },
        }
    } else {
        Value::Null
    };
    if let Some(daemon) = &running {
        if !lifecycle.python_available() {
            return Ok(refuse(
                daemon.clone(),
                "Python 3 is required to replace the daemon. Keeping the current connection.",
            ));
        }
    }
    let mut retried = false;
    let mut replace_flag = intent == Intent::Replace;
    let mut launched: Option<String> = None;
    let result = loop {
        let staged = match lifecycle.stage(&selected) {
            Ok(candidate) => candidate,
            Err(_) if running.is_some() => {
                let outcome = Ok(refuse(running.unwrap(), STAGING_FAILED));
                if launched.is_some() {
                    break outcome;
                }
                return outcome;
            }
            Err(reason) => {
                crate::shell_log!("Could not stage the bundled daemon: {reason}");
                let mut diagnostics = Diagnostics::reason(reason);
                diagnostics.bundled_version = Some(candidate.version.clone());
                return fall_back(lifecycle, reason, diagnostics, launched.as_deref());
            }
        };
        let current = lifecycle.discover();
        if current != running {
            match current {
                Some(daemon) => {
                    if !retried
                        && matches!(
                            replacement(
                                &candidate,
                                &daemon.version,
                                daemon.build_time,
                                &daemon.content_hash,
                                Intent::Connect
                            ),
                            Ok(true)
                        )
                    {
                        match daemon.predecessor() {
                            Ok(predecessor) => {
                                retried = true;
                                identity = predecessor;
                                replace_flag = false;
                                running = Some(daemon);
                            }
                            Err(_) => {
                                let outcome = Ok(refuse(
                                    daemon,
                                    "Cannot authenticate the replacement. Keeping the current connection.",
                                ));
                                if launched.is_some() {
                                    break outcome;
                                }
                                return outcome;
                            }
                        }
                    } else {
                        let outcome = attach_winner(daemon, running.as_ref(), &candidate);
                        if launched.is_some() {
                            break outcome;
                        }
                        return outcome;
                    }
                }
                None => {
                    let outcome = running
                        .filter(|daemon| lifecycle.still_healthy(daemon))
                        .map(|daemon| refuse(daemon, HEALTH_UNCERTAIN))
                        .ok_or(HEALTH_UNCERTAIN.into());
                    if launched.is_some() {
                        break outcome;
                    }
                    return outcome;
                }
            }
        }
        let stage = lifecycle.stage_ref(&staged);
        let launch = lifecycle.launch(staged, &identity, replace_flag);
        let settled = lifecycle.settle();
        // Only the stage whose own process became the daemon is last known good:
        // never the incumbent, and never a concurrent starter's daemon.
        if let (Some(daemon), Some(stage)) = (&settled, &stage) {
            if launch.spawned && Some(daemon) != running.as_ref() && lifecycle.became(daemon, stage)
            {
                lifecycle.record(stage, daemon);
            }
        }
        launched = stage.map(|stage| stage.name);
        match settled {
            Some(daemon) if Some(&daemon) == running.as_ref() => {
                break Ok(refuse(daemon, REPLACEMENT_FAILED));
            }
            Some(daemon) => {
                if !retried
                    && matches!(
                        replacement(
                            &candidate,
                            &daemon.version,
                            daemon.build_time,
                            &daemon.content_hash,
                            Intent::Connect,
                        ),
                        Ok(true)
                    )
                {
                    match daemon.predecessor() {
                        Ok(predecessor) => {
                            crate::shell_log!(
                                "Settled daemon v{} is older than bundled v{}; retrying replacement once",
                                daemon.version,
                                candidate.version
                            );
                            retried = true;
                            identity = predecessor;
                            replace_flag = false;
                            running = Some(daemon);
                            continue;
                        }
                        Err(_) => {
                            break Ok(refuse(
                                daemon,
                                "Cannot authenticate the replacement. Keeping the current connection.",
                            ));
                        }
                    }
                }
                break attach_winner(daemon, running.as_ref(), &candidate);
            }
            None if running.is_some() => {
                break Err(
                    "No healthy daemon was found after replacement. Retry to reconnect.".into(),
                );
            }
            None => {
                let reason = if launch.started {
                    NOT_HEALTHY
                } else {
                    START_FAILED
                };
                crate::shell_log!(
                    "The bundled daemon v{} did not start: {reason} (exit code {:?})",
                    candidate.version,
                    launch.exit_code
                );
                let mut diagnostics = Diagnostics::reason(reason);
                diagnostics.bundled_version = Some(candidate.version.clone());
                diagnostics.starter(launch.exit_code, &launch.stderr);
                if let Some(tail) = &diagnostics.stderr_tail {
                    crate::shell_log!("daemon-start stderr (tail):\n{tail}");
                }
                return fall_back(lifecycle, reason, diagnostics, launched.as_deref());
            }
        }
    };
    lifecycle.collect(
        launched.as_deref(),
        result.as_ref().ok().map(|answer| &answer.daemon),
    );
    result
}

/// The bundled daemon could not start and none is running: start the newest
/// health-verified stage that `daemon-minor-floor` admits, revalidated where
/// it is. This runs only on the no-daemon path, so it never replaces or stops
/// a running daemon.
fn fall_back<L: Lifecycle>(
    lifecycle: &L,
    reason: &'static str,
    mut diagnostics: Diagnostics,
    launched: Option<&str>,
) -> Result<ConnectionResult, ConnectionError> {
    let floor = lifecycle.floor();
    diagnostics.minor_floor = floor.label();
    let recorded = lifecycle.recorded();
    let eligible = lkg::eligible(&recorded, floor);
    if recorded.is_empty() {
        diagnostics.lkg = LkgState::None;
        crate::shell_log!("No last known good stage is recorded");
    } else if eligible.is_empty() {
        // A cross-minor downgrade could corrupt state a newer minor already
        // migrated; an unreadable floor is treated the same way.
        let newest = lkg::eligible(&recorded, Floor::Absent)
            .first()
            .map(|entry| entry.version.clone());
        diagnostics.lkg = LkgState::Blocked;
        diagnostics.floor_blocked = true;
        crate::shell_log!(
            "The fallback to v{} is blocked by daemon-minor-floor ({})",
            newest.as_deref().unwrap_or("?"),
            floor.label().unwrap_or_default()
        );
        diagnostics.lkg_version = newest;
    } else {
        diagnostics.lkg = LkgState::Invalid;
        for entry in eligible {
            diagnostics.lkg_version = Some(entry.version.clone());
            let package = match lifecycle.reopen(entry) {
                Ok(package) => package,
                Err(error) => {
                    crate::shell_log!(
                        "Last known good stage {} (v{}) failed revalidation: {error}",
                        entry.stage,
                        entry.version
                    );
                    continue;
                }
            };
            crate::shell_log!(
                "Starting last known good stage {} (v{})",
                entry.stage,
                entry.version
            );
            let launch = lifecycle.launch_kept(&package);
            match lifecycle.settle() {
                Some(daemon) => {
                    lifecycle.collect(launched, Some(&daemon));
                    let fallback = version_core(&daemon.version) == version_core(&entry.version);
                    diagnostics.lkg = LkgState::Running;
                    return Ok(ConnectionResult {
                        daemon,
                        refusal: None,
                        fallback: fallback.then(|| Box::new(diagnostics)),
                    });
                }
                None => {
                    diagnostics.lkg = LkgState::Failed;
                    crate::shell_log!(
                        "Last known good v{} did not become healthy (exit code {:?})",
                        entry.version,
                        launch.exit_code
                    );
                    break;
                }
            }
        }
    }
    lifecycle.collect(launched, None);
    Err(ConnectionError {
        reason,
        python_required: false,
        diagnostics: Some(Box::new(diagnostics)),
    })
}

fn package_boundary(resource_root: &Path) -> &Path {
    if cfg!(target_os = "macos") && resource_root.ends_with("Contents/Resources") {
        if let Some(app) = resource_root.ancestors().nth(2) {
            if app.extension().is_some_and(|extension| extension == "app") {
                return app;
            }
        }
    }
    resource_root
}

fn attach_winner(
    daemon: Daemon,
    running: Option<&Daemon>,
    candidate: &CandidateInfo,
) -> Result<ConnectionResult, ConnectionError> {
    match replacement(
        candidate,
        &daemon.version,
        daemon.build_time,
        &daemon.content_hash,
        Intent::Connect,
    ) {
        Ok(false) => return Ok(daemon.into()),
        Err(_) => {
            return Err(
                "An older or unidentified daemon won the handoff. Retry to reconnect.".into(),
            );
        }
        Ok(true) => {}
    }
    if let Some(predecessor) = running {
        if let (Some(winner), Some(previous)) = (
            parse_version(&daemon.version),
            parse_version(&predecessor.version),
        ) {
            let not_older = winner > previous
                || (winner == previous
                    && (predecessor.build_time <= 0
                        || daemon.build_time <= 0
                        || daemon.build_time >= predecessor.build_time));
            if not_older {
                return Ok(refuse(
                    daemon,
                    "Another daemon is serving an older core than this app. Attaching to it.",
                ));
            }
        }
    }
    Err("An older or unidentified daemon won the handoff. Retry to reconnect.".into())
}

// The stage is kept once a starter process exists, even if that start later
// fails: the process may already run from it. A refused spawn drops it.
fn launch(staged: Staged, cache: &Path, identity: &Value, replace: bool) -> Launch {
    let candidate = staged.candidate().clone();
    let mut stage = Some(staged);
    let mut spawned = || {
        if let Some(staged) = stage.take() {
            staged.keep();
        }
    };
    launch_candidate(&candidate, &mut spawned, cache, identity, replace)
}

fn launch_candidate(
    candidate: &Candidate,
    spawned: &mut impl FnMut(),
    cache: &Path,
    identity: &Value,
    replace: bool,
) -> Launch {
    let mut command = Command::new(&candidate.binary);
    command.current_dir(&candidate.root);
    for key in [
        "WS_HOSTED_SESSION",
        "WS_HOSTED_SESSION_KEY",
        "WS_HOSTED_SESSION_ROW",
        "WS_MCP_HARNESS_PID",
        "WS_MCP_PROJECT_ROOT",
        "WS_MCP_DASHBOARD_DEV_SOURCE",
        "WS_RSRC_DEV_CHECKOUT",
    ] {
        command.env_remove(key);
    }
    let mut manifests = std::ffi::OsString::new();
    for path in &candidate.config_manifests {
        if !manifests.is_empty() {
            manifests.push(";");
        }
        manifests.push(path);
    }
    command
        .env("WS_CACHE_HOME", cache)
        .env("WS_RSRC_ROOT", candidate.root.join("rsrc"))
        .env("WS_SKILLS_ROOT", candidate.root.join("skills"))
        .env("WS_MCP_CONFIG_MANIFESTS", manifests)
        .env("WS_MCP_RUNTIME_BINARY", &candidate.binary)
        .env("WS_MCP_RUNTIME_DIR", &candidate.root)
        .env("CLAUDE_PLUGIN_ROOT", &candidate.root)
        .env("WS_MCP_DAEMON_JOB_LIFETIME", "0")
        .args(["daemon-start", "--desktop-start", "--start-wait", START_WAIT_ARG])
        .stdin(Stdio::piped())
        .stdout(Stdio::null())
        // Captured on every platform for the recovery diagnostics. The
        // daemon itself does not inherit it, so the pipe ends with the starter.
        .stderr(Stdio::piped());
    if candidate.build_time > 0 {
        command.args(["--build-time", &candidate.build_time.to_string()]);
    }
    if replace && !identity.is_null() {
        command.arg("--replace");
    }
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        command.creation_flags(CREATE_NO_WINDOW);
        command.arg("--require-independent-lifetime");
    }
    let input = identity.to_string();
    let first = run_starter(&mut command, input.as_bytes(), spawned);
    if cfg!(windows) && !first.started && breakaway_denied(&first.stderr) {
        crate::shell_log!("WS_DAEMON_BREAKAWAY_DENIED=5. Retrying within the containing job.");
        command.env("WS_MCP_DAEMON_JOB_LIFETIME", "1");
        let retry = run_starter(&mut command, input.as_bytes(), spawned);
        return Launch {
            spawned: first.spawned || retry.spawned,
            ..retry
        };
    }
    first
}

fn breakaway_denied(stderr: &[u8]) -> bool {
    stderr
        .split(|byte| *byte == b'\n')
        .any(|line| line.strip_suffix(b"\r").unwrap_or(line) == b"WS_DAEMON_BREAKAWAY_DENIED=5")
}

/// Reads a pipe to its end, keeping the last [`STDERR_TAIL`] bytes: a starter
/// that writes more never blocks on, or loses, its pipe.
fn read_tail(mut input: impl Read) -> Vec<u8> {
    let mut tail = Vec::new();
    let mut buffer = [0; 4096];
    loop {
        match input.read(&mut buffer) {
            Ok(0) | Err(_) => break,
            Ok(count) => {
                tail.extend_from_slice(&buffer[..count]);
                if tail.len() > 2 * STDERR_TAIL {
                    tail.drain(..tail.len() - STDERR_TAIL);
                }
            }
        }
    }
    if tail.len() > STDERR_TAIL {
        tail.drain(..tail.len() - STDERR_TAIL);
    }
    tail
}

fn run_starter(command: &mut Command, input: &[u8], spawned: &mut impl FnMut()) -> Launch {
    // Exceeds `daemonStartWithEnsure`'s `2 * DefaultStartWait + startWait` (135s).
    run_starter_with_timeout(command, input, spawned, STARTER_TIMEOUT)
}

fn run_starter_with_timeout(
    command: &mut Command,
    input: &[u8],
    spawned: &mut impl FnMut(),
    timeout: Duration,
) -> Launch {
    let Ok(mut child) = command.spawn() else {
        return Launch::default();
    };
    spawned();
    let output = child.stderr.take().map(|stderr| {
        let (send, receive) = mpsc::channel();
        thread::spawn(move || {
            let _ = send.send(read_tail(stderr));
        });
        receive
    });
    let wrote_identity = child
        .stdin
        .take()
        .is_some_and(|mut stdin| stdin.write_all(input).is_ok());
    let drain_stderr = |rx: Option<mpsc::Receiver<Vec<u8>>>| {
        rx.and_then(|rx| rx.recv_timeout(Duration::from_millis(500)).ok())
            .unwrap_or_default()
    };
    // If writing stdin failed (e.g. BrokenPipe from an immediate crash on launch),
    // still poll briefly so we capture the real exit status before falling back to kill.
    let wait_budget = if wrote_identity {
        timeout
    } else {
        timeout.min(Duration::from_millis(500))
    };
    let deadline = Instant::now() + wait_budget;
    loop {
        match child.try_wait() {
            Ok(Some(status)) => {
                return Launch {
                    spawned: true,
                    started: wrote_identity && status.success(),
                    exit_code: status.code(),
                    stderr: drain_stderr(output),
                };
            }
            Ok(None) => {
                let Some(remaining) = deadline.checked_duration_since(Instant::now()) else {
                    break;
                };
                if remaining.is_zero() {
                    break;
                }
                thread::sleep(remaining.min(Duration::from_millis(50)));
            }
            Err(_) => break,
        }
    }
    let _ = child.kill();
    let exit_code = child.wait().ok().and_then(|status| status.code());
    Launch {
        spawned: true,
        started: false,
        exit_code,
        stderr: drain_stderr(output),
    }
}

#[cfg(test)]
mod tests;
