use super::*;
use std::{
    cell::{Cell, RefCell},
    collections::VecDeque,
    rc::Rc,
};

// Counts a drop that no launch took.
struct Stage(Option<Rc<Cell<u32>>>);

impl Drop for Stage {
    fn drop(&mut self) {
        if let Some(discarded) = &self.0 {
            discarded.set(discarded.get() + 1);
        }
    }
}

const NEW_STAGE: &str = "daemon-new";

struct Fixture {
    observations: RefCell<VecDeque<Option<Daemon>>>,
    settles: RefCell<VecDeque<Option<Daemon>>>,
    candidate_version: String,
    candidate_build_time: i64,
    candidate_content_hash: String,
    python: bool,
    healthy: bool,
    select_error: Option<DaemonPackageError>,
    stage_fails: bool,
    spawns: bool,
    start_succeeds: bool,
    running_sha: String,
    floor: Floor,
    recorded: Vec<lkg::Entry>,
    invalid_stages: Vec<&'static str>,
    actions: RefCell<Vec<&'static str>>,
    start: RefCell<Option<(Value, bool)>>,
    starts: RefCell<Vec<(Value, bool)>>,
    discarded: Rc<Cell<u32>>,
    kept_launches: RefCell<Vec<String>>,
    records: RefCell<Vec<(String, String)>>,
    collections: RefCell<Vec<(Option<String>, Option<String>)>>,
}

impl Fixture {
    fn with(
        before: Option<Daemon>,
        after_stage: Option<Daemon>,
        settled: Option<Daemon>,
    ) -> Self {
        Self {
            observations: RefCell::new([before, after_stage].into()),
            settles: RefCell::new([settled].into()),
            candidate_version: "0.50.8".into(),
            candidate_build_time: 0,
            candidate_content_hash: String::new(),
            python: true,
            healthy: true,
            select_error: None,
            stage_fails: false,
            spawns: true,
            start_succeeds: true,
            running_sha: sha('n'),
            floor: Floor::Absent,
            recorded: Vec::new(),
            invalid_stages: Vec::new(),
            actions: RefCell::default(),
            start: RefCell::default(),
            starts: RefCell::default(),
            discarded: Rc::default(),
            kept_launches: RefCell::default(),
            records: RefCell::default(),
            collections: RefCell::default(),
        }
    }

    /// No daemon runs: the bundled start is the only attempt before the
    /// fallback, whose settles follow.
    fn alone(settles: impl IntoIterator<Item = Option<Daemon>>) -> Self {
        let mut fixture = Self::with(None, None, None);
        *fixture.settles.get_mut() = settles.into_iter().collect();
        fixture
    }

    fn lkg_launches(&self) -> Vec<String> {
        self.kept_launches.borrow().clone()
    }
}

fn sha(digit: char) -> String {
    digit.to_string().repeat(64)
}

fn entry(stage: &str, version: &str) -> lkg::Entry {
    lkg::Entry {
        stage: stage.into(),
        version: version.into(),
        binary_sha256: sha('a'),
        verified_at: 1,
    }
}

fn residual_file() -> DaemonPackageError {
    DaemonPackageError::UnexpectedFile {
        tree: "rsrc".into(),
        path: "rsrc/x/.pi.md".into(),
    }
}

impl Lifecycle for Fixture {
    type Package = String;
    type Staged = Stage;

    fn discover(&self) -> Option<Daemon> {
        self.observations
            .borrow_mut()
            .pop_front()
            .expect("unexpected discovery")
    }
    fn select(&self) -> Result<(String, CandidateInfo), DaemonPackageError> {
        self.actions.borrow_mut().push("select");
        match &self.select_error {
            Some(error) => Err(error.clone()),
            None => Ok((
                "bundled".into(),
                CandidateInfo {
                    version: self.candidate_version.clone(),
                    build_time: self.candidate_build_time,
                    content_hash: self.candidate_content_hash.clone(),
                },
            )),
        }
    }
    fn bundled_version(&self) -> Option<String> {
        Some(self.candidate_version.clone())
    }
    fn stage(&self, _: &String) -> Result<Stage, &'static str> {
        self.actions.borrow_mut().push("stage");
        if self.stage_fails {
            Err("staging failed")
        } else {
            Ok(Stage(Some(self.discarded.clone())))
        }
    }
    fn python_available(&self) -> bool {
        self.actions.borrow_mut().push("python");
        self.python
    }
    fn still_healthy(&self, _: &Daemon) -> bool {
        self.actions.borrow_mut().push("health");
        self.healthy
    }
    fn stage_ref(&self, _: &Stage) -> Option<StageRef> {
        Some(StageRef {
            name: NEW_STAGE.into(),
            version: version_core(&self.candidate_version).unwrap_or([0, 50, 8]),
            binary_sha256: sha('n'),
        })
    }
    fn launch(&self, mut staged: Stage, identity: &Value, replace: bool) -> Launch {
        staged.0 = None;
        self.actions.borrow_mut().push("launch");
        *self.start.borrow_mut() = Some((identity.clone(), replace));
        self.starts.borrow_mut().push((identity.clone(), replace));
        Launch {
            spawned: self.spawns,
            started: self.start_succeeds,
            exit_code: Some(if self.start_succeeds { 0 } else { 78 }),
            stderr: b"daemon-start: token=0123 refused\n".to_vec(),
        }
    }
    fn settle(&self) -> Option<Daemon> {
        self.actions.borrow_mut().push("settle");
        self.settles.borrow_mut().pop_front().flatten()
    }
    fn became(&self, daemon: &Daemon, stage: &StageRef) -> bool {
        version_core(&daemon.version) == Some(stage.version)
            && self.running_sha == stage.binary_sha256
    }
    fn record(&self, stage: &StageRef, daemon: &Daemon) {
        self.records
            .borrow_mut()
            .push((stage.name.clone(), daemon.version.clone()));
    }
    fn floor(&self) -> Floor {
        self.actions.borrow_mut().push("floor");
        self.floor
    }
    fn recorded(&self) -> Vec<lkg::Entry> {
        self.recorded.clone()
    }
    fn reopen(&self, entry: &lkg::Entry) -> Result<String, DaemonPackageError> {
        self.actions.borrow_mut().push("reopen");
        if self.invalid_stages.contains(&entry.stage.as_str()) {
            Err(DaemonPackageError::HashMismatch {
                path: "ws-mcp".into(),
            })
        } else {
            Ok(entry.stage.clone())
        }
    }
    fn launch_kept(&self, package: &String) -> Launch {
        self.actions.borrow_mut().push("lkg-launch");
        self.kept_launches.borrow_mut().push(package.clone());
        Launch {
            spawned: true,
            started: true,
            ..Launch::default()
        }
    }
    fn collect(&self, launched: Option<&str>, running: Option<&Daemon>) {
        self.collections.borrow_mut().push((
            launched.map(str::to_owned),
            running.map(|daemon| daemon.version.clone()),
        ));
    }
}

#[test]
fn missing_start_and_raced_attachment_require_no_drain() {
    let winner = Daemon::fixture(31, "0.50.8");
    let lifecycle = Fixture::with(None, None, Some(winner.clone()));
    let answer = connect_with(&lifecycle, Intent::Connect).unwrap();
    assert!(answer.daemon == winner && answer.refusal.is_none() && answer.fallback.is_none());
    assert_eq!(*lifecycle.start.borrow(), Some((Value::Null, false)));
    assert_eq!(
        *lifecycle.actions.borrow(),
        ["python", "select", "stage", "launch", "settle"]
    );
    // The launched stage became the daemon: it is recorded, and kept.
    assert_eq!(
        *lifecycle.records.borrow(),
        [(NEW_STAGE.to_owned(), "0.50.8".to_owned())]
    );
    assert_eq!(
        *lifecycle.collections.borrow(),
        [(Some(NEW_STAGE.to_owned()), Some("0.50.8".to_owned()))]
    );

    let raced = Fixture::with(None, Some(winner.clone()), None);
    let answer = connect_with(&raced, Intent::Connect).unwrap();
    assert!(answer.daemon == winner && answer.refusal.is_none());
    assert!(raced.start.borrow().is_none());
    // The stage the raced start never launched is removed.
    assert_eq!(lifecycle.discarded.get(), 0);
    assert_eq!(raced.discarded.get(), 1);
    // An attach-only start records nothing and collects nothing.
    assert!(raced.records.borrow().is_empty());
    assert!(raced.collections.borrow().is_empty());
}

#[test]
fn automatic_minor_and_explicit_same_core_replacement_use_the_observed_identity() {
    let successor = Daemon::fixture(31, "0.50.8");
    for (running, intent, replace) in [
        ("0.49.7", Intent::Connect, false),
        ("0.50.8-dev", Intent::Replace, true),
    ] {
        let prior = Daemon::fixture(12, running);
        let lifecycle =
            Fixture::with(Some(prior.clone()), Some(prior), Some(successor.clone()));
        let answer = connect_with(&lifecycle, intent).unwrap();
        assert!(answer.daemon == successor && answer.refusal.is_none());
        let data = lifecycle.start.borrow();
        let (identity, explicit) = data.as_ref().unwrap();
        assert_eq!(identity["pid"], 12);
        assert_eq!(identity["version"], running);
        assert!(identity.get("token").is_none());
        assert_eq!(*explicit, replace);
        assert_eq!(lifecycle.records.borrow().len(), 1);
    }
}

#[test]
fn newer_daemon_and_recovery_attach_without_staging() {
    for (version, intent, refusal, actions) in [
        ("0.51.0", Intent::Connect, None, &["select"][..]),
        (
            "0.51.0",
            Intent::Replace,
            Some(NEWER_RUNNING),
            &["select"][..],
        ),
        ("0.49.7", Intent::Recover, None, &[][..]),
    ] {
        let prior = Daemon::fixture(12, version);
        let lifecycle = Fixture::with(Some(prior.clone()), None, None);
        let answer = connect_with(&lifecycle, intent).unwrap();
        assert!(answer.daemon == prior);
        assert_eq!(answer.refusal, refusal);
        assert_eq!(lifecycle.actions.borrow().as_slice(), actions);
    }
}

#[test]
fn staging_refusal_uncertain_endpoint_and_failed_start_keep_the_incumbent() {
    let prior = Daemon::fixture(12, "0.50.8");
    let mut failed_stage = Fixture::with(Some(prior.clone()), None, None);
    failed_stage.stage_fails = true;
    let uncertain = Fixture::with(Some(prior.clone()), None, None);
    let mut failed_start = Fixture::with(
        Some(prior.clone()),
        Some(prior.clone()),
        Some(prior.clone()),
    );
    failed_start.start_succeeds = false;
    for (fixture, reason, launched) in [
        (failed_stage, STAGING_FAILED, false),
        (uncertain, HEALTH_UNCERTAIN, false),
        (failed_start, REPLACEMENT_FAILED, true),
    ] {
        let answer = connect_with(&fixture, Intent::Replace).unwrap();
        assert!(answer.daemon == prior);
        assert_eq!(answer.refusal, Some(reason));
        assert_eq!(fixture.start.borrow().is_some(), launched);
        // A started process may use its stage even when the start failed.
        let staged = reason != STAGING_FAILED;
        assert_eq!(fixture.discarded.get(), u32::from(staged && !launched));
    }
}

// With a daemon running, every bundled failure keeps today's outcome:
// the fallback never starts a stage beside, or instead of, a daemon.
#[test]
fn a_running_daemon_is_never_joined_or_replaced_by_a_fallback() {
    let prior = Daemon::fixture(12, "0.49.7");
    let mut rejected = Fixture::with(Some(prior.clone()), None, None);
    rejected.select_error = Some(residual_file());
    let mut failed_stage = Fixture::with(Some(prior.clone()), None, None);
    failed_stage.stage_fails = true;
    let failed_start = Fixture::with(Some(prior.clone()), Some(prior.clone()), None);
    let incumbent = Fixture::with(
        Some(prior.clone()),
        Some(prior.clone()),
        Some(prior.clone()),
    );
    // Automatic replacement of an older daemon takes the same paths.
    let mut connect_rejected = Fixture::with(Some(prior.clone()), None, None);
    connect_rejected.select_error = Some(residual_file());
    let mut connect_failed_stage = Fixture::with(Some(prior.clone()), None, None);
    connect_failed_stage.stage_fails = true;
    let connect_failed_start = Fixture::with(Some(prior.clone()), Some(prior.clone()), None);
    for (name, mut fixture, intent) in [
        ("rejected", rejected, Intent::Replace),
        ("failed stage", failed_stage, Intent::Replace),
        ("failed start", failed_start, Intent::Replace),
        ("incumbent survives", incumbent, Intent::Replace),
        ("connect rejected", connect_rejected, Intent::Connect),
        ("connect failed stage", connect_failed_stage, Intent::Connect),
        ("connect failed start", connect_failed_start, Intent::Connect),
    ] {
        fixture.recorded = vec![entry("daemon-lkg", "0.50.7")];
        let _ = connect_with(&fixture, intent);
        let actions = fixture.actions.borrow();
        assert!(
            !actions.contains(&"floor") && !actions.contains(&"lkg-launch"),
            "{name}: {actions:?}"
        );
        // The incumbent answering the settle is not the new stage's.
        assert!(fixture.records.borrow().is_empty(), "{name}");
    }
}

#[test]
fn a_concurrent_starters_daemon_is_not_recorded_as_last_known_good() {
    // A different version won the start.
    let other = Daemon::fixture(40, "0.51.0");
    let lifecycle = Fixture::alone([Some(other.clone())]);
    let answer = connect_with(&lifecycle, Intent::Connect).unwrap();
    assert!(answer.daemon == other);
    assert!(lifecycle.records.borrow().is_empty());
    // The same version, but the singleton runs another binary.
    let mut lifecycle = Fixture::alone([Some(Daemon::fixture(41, "0.50.8"))]);
    lifecycle.running_sha = sha('o');
    connect_with(&lifecycle, Intent::Connect).unwrap();
    assert!(lifecycle.records.borrow().is_empty());
    // A matching daemon that no process of this start could have become.
    let mut lifecycle = Fixture::alone([Some(Daemon::fixture(42, "0.50.8"))]);
    lifecycle.spawns = false;
    connect_with(&lifecycle, Intent::Connect).unwrap();
    assert!(lifecycle.records.borrow().is_empty());
}

#[test]
fn a_residual_file_falls_back_to_the_last_known_good_stage_in_place() {
    let lkg = Daemon::fixture(50, "0.50.7");
    let mut lifecycle = Fixture::alone([Some(lkg.clone())]);
    lifecycle.select_error = Some(residual_file());
    lifecycle.recorded = vec![entry("daemon-lkg", "0.50.7")];
    let answer = connect_with(&lifecycle, Intent::Connect).unwrap();
    assert!(answer.daemon == lkg && answer.refusal.is_none());
    let fallback = answer.fallback.expect("fallback notice");
    assert_eq!(fallback.variant.as_deref(), Some("UnexpectedFile"));
    assert_eq!(fallback.tree.as_deref(), Some("rsrc"));
    assert_eq!(fallback.path.as_deref(), Some("rsrc/x/.pi.md"));
    assert_eq!(fallback.bundled_version.as_deref(), Some("0.50.8"));
    assert_eq!(fallback.lkg, LkgState::Running);
    assert_eq!(fallback.lkg_version.as_deref(), Some("0.50.7"));
    // Revalidated and launched where it is: no stage, no copy.
    assert_eq!(
        *lifecycle.actions.borrow(),
        ["python", "select", "floor", "reopen", "lkg-launch", "settle"]
    );
    assert_eq!(lifecycle.lkg_launches(), ["daemon-lkg"]);
    assert!(lifecycle.records.borrow().is_empty());
}

#[test]
fn a_failed_bundled_start_falls_back_and_collects_around_the_pending_stage() {
    let lkg = Daemon::fixture(50, "0.50.7");
    let mut lifecycle = Fixture::alone([None, Some(lkg)]);
    lifecycle.start_succeeds = false;
    lifecycle.recorded = vec![entry("daemon-a", "0.49.0"), entry("daemon-b", "0.50.7")];
    let answer = connect_with(&lifecycle, Intent::Connect).unwrap();
    let fallback = answer.fallback.unwrap();
    assert_eq!(fallback.reason, START_FAILED);
    assert_eq!(fallback.exit_code, Some(78));
    // The starter's stderr is kept, redacted.
    let tail = fallback.stderr_tail.unwrap();
    assert!(tail.contains("refused") && !tail.contains("0123"), "{tail}");
    assert_eq!(lifecycle.lkg_launches(), ["daemon-b"]);
    // The failed stage may still come up late: collection keeps it.
    assert_eq!(
        *lifecycle.collections.borrow(),
        [(Some(NEW_STAGE.to_owned()), Some("0.50.7".to_owned()))]
    );

    // The newest stage fails revalidation; the next eligible one is tried.
    let mut lifecycle = Fixture::alone([None, Some(Daemon::fixture(51, "0.50.1"))]);
    lifecycle.recorded = vec![entry("daemon-b", "0.50.7"), entry("daemon-a", "0.50.1")];
    lifecycle.invalid_stages = vec!["daemon-b"];
    let answer = connect_with(&lifecycle, Intent::Connect).unwrap();
    assert_eq!(answer.fallback.unwrap().reason, NOT_HEALTHY);
    assert_eq!(lifecycle.lkg_launches(), ["daemon-a"]);
}

#[test]
fn the_minor_floor_blocks_a_cross_minor_fallback_and_fails_closed() {
    for floor in [Floor::At([0, 51]), Floor::Unreadable] {
        let mut lifecycle = Fixture::alone([]);
        lifecycle.select_error = Some(residual_file());
        lifecycle.floor = floor;
        lifecycle.recorded = vec![entry("daemon-lkg", "0.50.7")];
        let error = connect_with(&lifecycle, Intent::Connect).err().unwrap();
        assert_eq!(error.reason, PACKAGE_REJECTED);
        let diagnostics = error.diagnostics.unwrap();
        assert!(diagnostics.floor_blocked);
        assert_eq!(diagnostics.lkg, LkgState::Blocked);
        assert_eq!(diagnostics.lkg_version.as_deref(), Some("0.50.7"));
        assert_eq!(diagnostics.minor_floor, floor.label());
        assert!(lifecycle.lkg_launches().is_empty());
        assert!(!lifecycle.actions.borrow().contains(&"reopen"));
    }
    // A stage at the floor's minor is admitted.
    let mut lifecycle = Fixture::alone([Some(Daemon::fixture(50, "0.51.2"))]);
    lifecycle.select_error = Some(residual_file());
    lifecycle.floor = Floor::At([0, 51]);
    lifecycle.recorded = vec![entry("daemon-lkg", "0.51.2")];
    assert!(connect_with(&lifecycle, Intent::Connect)
        .unwrap()
        .fallback
        .is_some());
}

#[test]
fn without_a_usable_stage_the_failure_reaches_the_recovery_view() {
    // A fresh upgrade has no index yet.
    let mut fresh = Fixture::alone([]);
    fresh.select_error = Some(residual_file());
    let error = connect_with(&fresh, Intent::Connect).err().unwrap();
    let diagnostics = error.diagnostics.unwrap();
    assert_eq!(diagnostics.lkg, LkgState::None);
    assert_eq!(diagnostics.variant.as_deref(), Some("UnexpectedFile"));
    assert!(!diagnostics.floor_blocked);
    assert_eq!(*fresh.collections.borrow(), [(None, None)]);

    let mut invalid = Fixture::alone([None]);
    invalid.recorded = vec![entry("daemon-lkg", "0.50.7")];
    invalid.invalid_stages = vec!["daemon-lkg"];
    let error = connect_with(&invalid, Intent::Connect).err().unwrap();
    assert_eq!(error.diagnostics.unwrap().lkg, LkgState::Invalid);

    let mut failed = Fixture::alone([None, None]);
    failed.stage_fails = true;
    failed.recorded = vec![entry("daemon-lkg", "0.50.7")];
    let error = connect_with(&failed, Intent::Connect).err().unwrap();
    assert_eq!(error.reason, "staging failed");
    let diagnostics = error.diagnostics.unwrap();
    assert_eq!(diagnostics.lkg, LkgState::Failed);
    assert_eq!(diagnostics.bundled_version.as_deref(), Some("0.50.8"));
    assert_eq!(failed.lkg_launches(), ["daemon-lkg"]);
}

#[test]
fn missing_python_prevents_staging_and_start() {
    let mut missing = Fixture::with(None, None, None);
    missing.python = false;
    missing.recorded = vec![entry("daemon-lkg", "0.50.7")];
    let error = connect_with(&missing, Intent::Connect).err().unwrap();
    assert!(error.python_required);
    assert_eq!(*missing.actions.borrow(), ["python"]);

    let prior = Daemon::fixture(12, "0.49.7");
    let mut replacing = Fixture::with(Some(prior.clone()), None, None);
    replacing.python = false;
    let answer = connect_with(&replacing, Intent::Connect).unwrap();
    assert!(answer.daemon == prior && answer.refusal.unwrap().contains("Python 3"));
    assert_eq!(*replacing.actions.borrow(), ["select", "python"]);
}

#[test]
fn numeric_core_controls_automatic_and_explicit_replacement() {
    let candidate = CandidateInfo {
        version: "0.50.8".into(),
        build_time: 0,
        content_hash: String::new(),
    };
    for (running, intent, want) in [
        ("0.49.99", Intent::Connect, Ok(true)),
        ("0.50.7", Intent::Connect, Ok(true)),
        ("v0.50.8-canary.1", Intent::Connect, Ok(true)),
        ("0.50.8-dev", Intent::Replace, Ok(true)),
        ("0.50.8", Intent::Connect, Ok(false)),
        ("0.50.8", Intent::Replace, Ok(true)),
        ("0.51.0", Intent::Connect, Ok(false)),
        ("1.0.0", Intent::Replace, Err(NEWER_RUNNING)),
        ("garbage", Intent::Connect, Err(VERSION_UNKNOWN)),
    ] {
        assert_eq!(replacement(&candidate, running, 0, "", intent), want, "{running}");
    }
    for invalid in [
        "0.50",
        "0.50.8-",
        "0.50.+8",
        "0.50.8/extra",
        "0.50.9007199254740992",
    ] {
        assert!(version_core(invalid).is_none(), "{invalid}");
    }
}

// The production half of the recording rule: the digest comes from the
// singleton's last-running-executable.json under <cache>/dashboard.
#[test]
fn the_native_lifecycle_records_only_its_own_stage_and_collects_around_it() {
    use std::fs;
    let temp = tempfile::tempdir().unwrap();
    let cache = temp.path().join("cache");
    let dashboard = cache.join("dashboard");
    let user = temp.path().join("user");
    let stages = user.join("daemon-stages");
    fs::create_dir_all(&dashboard).unwrap();
    fs::create_dir_all(&stages).unwrap();
    let native = NativeLifecycle {
        cache,
        resource_root: Err("no resources"),
        user_data: Ok(user),
    };
    let running = |digest: &str| {
        let record = serde_json::json!({"schema_version": 1, "executable": "ws-mcp",
            "version": "0.52.1", "binary_sha256": digest, "build_time": 0});
        fs::write(
            dashboard.join("last-running-executable.json"),
            record.to_string(),
        )
        .unwrap();
    };
    let stage = StageRef {
        name: "daemon-new".into(),
        version: [0, 52, 1],
        binary_sha256: sha('a'),
    };
    let daemon = Daemon::fixture(7, "0.52.1-dev");
    // No record of the running binary: never this stage's process.
    assert!(!native.became(&daemon, &stage));
    running(&sha('a').to_ascii_uppercase());
    assert!(native.became(&daemon, &stage));
    assert!(!native.became(&Daemon::fixture(7, "0.52.2"), &stage));
    running(&sha('b'));
    assert!(!native.became(&daemon, &stage));

    native.record(&stage, &daemon);
    let recorded = native.recorded();
    assert_eq!(recorded.len(), 1);
    assert_eq!(
        (recorded[0].stage.as_str(), recorded[0].version.as_str()),
        ("daemon-new", "0.52.1-dev")
    );
    assert_eq!(recorded[0].binary_sha256, sha('a'));

    let metadata = if cfg!(windows) {
        "ws-mcp.exe.metadata.json"
    } else {
        "ws-mcp.metadata.json"
    };
    for (name, version, digest) in [
        ("daemon-new", "0.52.1", 'a'),
        ("daemon-running", "0.40.0", 'c'),
        ("daemon-old", "0.30.0", 'd'),
    ] {
        fs::create_dir_all(stages.join(name).join("rsrc")).unwrap();
        let value = serde_json::json!({"version": version, "binary_sha256": sha(digest)});
        fs::write(stages.join(name).join(metadata), value.to_string()).unwrap();
    }
    running(&sha('c'));
    native.collect(Some("daemon-new"), Some(&Daemon::fixture(9, "0.41.0")));
    assert!(stages.join("daemon-new").is_dir());
    assert!(stages.join("daemon-running").is_dir());
    assert!(!stages.join("daemon-old").exists());
}

#[test]
fn the_stderr_capture_keeps_only_the_tail() {
    let mut bytes = vec![b'a'; 3 * STDERR_TAIL];
    bytes.extend_from_slice(b"last line\n");
    let tail = read_tail(&bytes[..]);
    assert_eq!(tail.len(), STDERR_TAIL);
    assert!(tail.ends_with(b"last line\n"));
    assert_eq!(read_tail(&b"short"[..]), b"short");
}

#[cfg(unix)]
#[test]
fn only_a_spawned_starter_takes_its_stage() {
    let mut taken = 0;
    let refused = run_starter(&mut Command::new("/nonexistent/ws-mcp"), b"{}", &mut || {
        taken += 1
    });
    assert!(!refused.spawned && !refused.started);
    assert_eq!(taken, 0);
    let mut command = Command::new("sh");
    command
        .args(["-c", "cat >/dev/null; echo starter-said >&2; exit 3"])
        .stdin(Stdio::piped())
        .stdout(Stdio::null())
        .stderr(Stdio::piped());
    let launch = run_starter(&mut command, b"{}", &mut || taken += 1);
    assert!(launch.spawned && !launch.started);
    assert_eq!(launch.exit_code, Some(3));
    assert_eq!(launch.stderr, b"starter-said\n");
    assert_eq!(taken, 1);
}

#[cfg(unix)]
#[test]
fn immediate_crash_before_reading_stdin_captures_exit_code_and_stderr() {
    let mut command = Command::new("sh");
    command
        .args(["-c", "echo crash-on-launch >&2; exit 42"])
        .stdin(Stdio::piped())
        .stdout(Stdio::null())
        .stderr(Stdio::piped());
    // Larger than the OS pipe buffer so write_all fails with BrokenPipe when
    // the child exits immediately without reading stdin.
    let oversized_input = vec![b'x'; 256 * 1024];
    let launch = run_starter_with_timeout(
        &mut command,
        &oversized_input,
        &mut || {},
        Duration::from_secs(5),
    );
    assert!(launch.spawned && !launch.started);
    assert_eq!(launch.exit_code, Some(42));
    assert_eq!(launch.stderr, b"crash-on-launch\n");
}

#[cfg(unix)]
#[test]
fn starter_timeout_kills_child_and_still_captures_stderr() {
    let mut command = Command::new("sh");
    // Use `exec` so killing the child closes stderr directly with no grandchild holding it open.
    command
        .args(["-c", "echo hung-before-timeout >&2; exec sleep 10"])
        .stdin(Stdio::piped())
        .stdout(Stdio::null())
        .stderr(Stdio::piped());
    let launch = run_starter_with_timeout(
        &mut command,
        b"{}",
        &mut || {},
        Duration::from_millis(200),
    );
    assert!(launch.spawned && !launch.started);
    assert_eq!(launch.exit_code, None);
    assert_eq!(launch.stderr, b"hung-before-timeout\n");
}

#[test]
fn only_the_exact_os_signal_permits_a_job_lifetime_retry() {
    assert!(breakaway_denied(b"log\r\nWS_DAEMON_BREAKAWAY_DENIED=5\r\n"));
    assert!(!breakaway_denied(b"WS_DAEMON_BREAKAWAY_DENIED=50\n"));
    assert!(!breakaway_denied(
        b"spawn error: WS_DAEMON_BREAKAWAY_DENIED=5\n"
    ));
    assert!(!breakaway_denied(b"Access denied\n"));
}

#[test]
fn late_starting_older_daemon_triggers_one_bounded_replacement_pass() {
    // Initial discover sees None (older daemon still holding lock),
    // settle returns the late-starting older daemon, bounded retry replaces it.
    let old = Daemon::fixture(11, "0.50.7");
    let new = Daemon::fixture(22, "0.50.8");
    let lifecycle = Fixture::with(None, None, Some(old.clone()));
    lifecycle.observations.borrow_mut().push_back(Some(old.clone()));
    lifecycle.settles.borrow_mut().push_back(Some(new.clone()));
    let answer = connect_with(&lifecycle, Intent::Connect).unwrap();
    assert!(answer.daemon == new && answer.refusal.is_none());
    let starts = lifecycle.starts.borrow();
    assert_eq!(starts.len(), 2);
    assert_eq!(starts[0], (Value::Null, false));
    assert_eq!(starts[1].0["pid"], 11);
    assert_eq!(starts[1].0["version"], "0.50.7");
    assert!(!starts[1].1);

    // If an older daemon finishes starting during staging (before launch),
    // replace it directly instead of silently attaching.
    let pre_launch = Fixture::with(None, Some(old.clone()), Some(new.clone()));
    let answer = connect_with(&pre_launch, Intent::Connect).unwrap();
    assert!(answer.daemon == new && answer.refusal.is_none());
    let pre_starts = pre_launch.starts.borrow();
    assert_eq!(pre_starts.len(), 1);
    assert_eq!(pre_starts[0].0["pid"], 11);
    assert_eq!(pre_starts[0].0["version"], "0.50.7");

    // If the retry still fails to replace the incumbent, it stops after 1 retry.
    let stuck = Fixture::with(None, None, Some(old.clone()));
    stuck.observations.borrow_mut().push_back(Some(old.clone()));
    stuck.settles.borrow_mut().push_back(Some(old.clone()));
    let answer = connect_with(&stuck, Intent::Connect).unwrap();
    assert!(answer.daemon == old && answer.refusal == Some(REPLACEMENT_FAILED));
    assert_eq!(stuck.starts.borrow().len(), 2);

    // If a second distinct older daemon wins the retry, never loop infinitely.
    let other_old = Daemon::fixture(19, "0.50.6");
    let looped = Fixture::with(None, None, Some(old.clone()));
    looped.observations.borrow_mut().push_back(Some(old.clone()));
    looped.settles.borrow_mut().push_back(Some(other_old));
    assert!(connect_with(&looped, Intent::Connect).is_err());
    assert_eq!(looped.starts.borrow().len(), 2);

    // A newer late-starting daemon is attached directly without retrying.
    let newer = Daemon::fixture(33, "0.51.0");
    let newer_race = Fixture::with(None, None, Some(newer.clone()));
    let answer = connect_with(&newer_race, Intent::Connect).unwrap();
    assert!(answer.daemon == newer && answer.refusal.is_none());
    assert_eq!(newer_race.starts.borrow().len(), 1);
}

#[test]
fn semver_prerelease_and_equal_version_build_time_prevent_ping_pong() {
    let release = CandidateInfo {
        version: "0.54.0".into(),
        build_time: 2000,
        content_hash: sha('b'),
    };
    assert_eq!(replacement(&release, "0.54.0-canary.1", 9000, &sha('a'), Intent::Connect), Ok(true));
    assert_eq!(replacement(&release, "0.54.0", 1000, &sha('a'), Intent::Connect), Ok(true));
    // Identical binary bytes stay even when copy mtimes differ; explicit Replace still swaps.
    assert_eq!(replacement(&release, "0.54.0", 1000, &sha('b'), Intent::Connect), Ok(false));
    assert_eq!(replacement(&release, "0.54.0", 1000, &sha('b'), Intent::Replace), Ok(true));
    assert_eq!(replacement(&release, "0.54.0", 2000, &sha('a'), Intent::Connect), Ok(false));
    assert_eq!(replacement(&release, "0.54.0", 3000, &sha('a'), Intent::Connect), Ok(false));
    assert_eq!(replacement(&release, "0.54.0", 0, &sha('a'), Intent::Connect), Ok(false));
    assert_eq!(replacement(&release, "0.54.0", 3000, &sha('a'), Intent::Replace), Ok(true));
    assert_eq!(replacement(&release, "0.55.0", 1000, &sha('a'), Intent::Connect), Ok(false));
    assert_eq!(replacement(&release, "0.55.0", 1000, &sha('a'), Intent::Replace), Err(NEWER_RUNNING));

    let alpha10 = CandidateInfo {
        version: "0.54.0-alpha.10+build.1".into(),
        build_time: 2000,
        content_hash: sha('b'),
    };
    assert_eq!(replacement(&alpha10, "0.54.0-alpha.2", 9000, &sha('a'), Intent::Connect), Ok(true));
    assert_eq!(replacement(&alpha10, "0.54.0-alpha.10+build.2", 2000, &sha('a'), Intent::Connect), Ok(false));
    assert_eq!(replacement(&alpha10, "0.54.0", 1000, &sha('a'), Intent::Connect), Ok(false));
    assert_eq!(replacement(&alpha10, "0.54.0", 1000, &sha('a'), Intent::Replace), Err(NEWER_RUNNING));

    let unknown_bt = CandidateInfo {
        version: "0.54.0".into(),
        build_time: 0,
        content_hash: sha('b'),
    };
    assert_eq!(replacement(&unknown_bt, "0.54.0", 1000, &sha('a'), Intent::Connect), Ok(false));

    // End-to-end: strictly newer equal-version build replaces, then older does not ping-pong.
    let older_daemon = Daemon::fixture(14, "0.54.0")
        .with_build_time(1000)
        .with_content_hash(&sha('a'));
    let newer_daemon = Daemon::fixture(15, "0.54.0")
        .with_build_time(2000)
        .with_content_hash(&sha('b'));
    let mut upgrade = Fixture::with(
        Some(older_daemon.clone()),
        Some(older_daemon),
        Some(newer_daemon.clone()),
    );
    upgrade.candidate_version = "0.54.0".into();
    upgrade.candidate_build_time = 2000;
    upgrade.candidate_content_hash = sha('b');
    let answer = connect_with(&upgrade, Intent::Connect).unwrap();
    assert!(answer.daemon == newer_daemon && answer.refusal.is_none());
    assert_eq!(upgrade.starts.borrow().len(), 1);

    let mut no_ping_pong = Fixture::with(Some(newer_daemon.clone()), None, None);
    no_ping_pong.candidate_version = "0.54.0".into();
    no_ping_pong.candidate_build_time = 1000;
    no_ping_pong.candidate_content_hash = sha('a');
    let answer = connect_with(&no_ping_pong, Intent::Connect).unwrap();
    assert!(answer.daemon == newer_daemon && answer.refusal.is_none());
    assert!(no_ping_pong.starts.borrow().is_empty());

    // Identical bytes with a newer copy mtime stay attached without restarting.
    let mut same_bytes = Fixture::with(Some(newer_daemon.clone()), None, None);
    same_bytes.candidate_version = "0.54.0".into();
    same_bytes.candidate_build_time = 9000;
    same_bytes.candidate_content_hash = sha('b');
    let answer = connect_with(&same_bytes, Intent::Connect).unwrap();
    assert!(answer.daemon == newer_daemon && answer.refusal.is_none());
    assert!(same_bytes.starts.borrow().is_empty());
}

#[test]
fn start_wait_and_starter_timeout_match_go_ensure_budget() {
    assert_eq!(START_WAIT_SECS, 45);
    assert_eq!(START_WAIT_ARG, "45s");
    // Go `daemonStartWithEnsure` budgets `2 * DefaultStartWait + startWait` = 135s.
    assert!(STARTER_TIMEOUT > Duration::from_secs(135));
    assert_eq!(STARTER_TIMEOUT, Duration::from_secs(140));
}

#[test]
fn compare_daemon_versions_follows_semver_and_rejects_unparseable() {
    assert_eq!(
        compare_daemon_versions("0.55.0", "0.54.1"),
        Some(Ordering::Greater)
    );
    assert_eq!(
        compare_daemon_versions(" 0.54.1 ", "v0.54.1-dev"),
        Some(Ordering::Greater)
    );
    assert_eq!(
        compare_daemon_versions("0.54.0", "0.54.1"),
        Some(Ordering::Less)
    );
    assert_eq!(
        compare_daemon_versions("0.54.1+build.1", "0.54.1+build.2"),
        Some(Ordering::Equal)
    );
    assert_eq!(compare_daemon_versions("", "0.54.1"), None);
    assert_eq!(compare_daemon_versions("0.55.0", ""), None);
}
