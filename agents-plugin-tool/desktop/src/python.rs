use std::{
    ffi::{OsStr, OsString},
    process::{Command, Stdio},
    thread,
    time::{Duration, Instant},
};

const PROBE_CODE: &str = "import sys; raise SystemExit(0 if sys.version_info[0] >= 3 else 1)";
const PROBE_TIMEOUT: Duration = Duration::from_secs(2);

pub fn available() -> bool {
    available_with(
        std::env::var_os("WS_MCP_HOLDER_PYTHON"),
        cfg!(target_os = "windows"),
        |program, prefix_args| probe_candidate(program, prefix_args, PROBE_TIMEOUT),
    )
}

fn candidates(env_override: Option<OsString>, is_windows: bool) -> Vec<(OsString, Vec<&'static str>)> {
    if let Some(value) = env_override.filter(|value| !value.is_empty()) {
        return vec![(value, Vec::new())];
    }
    if is_windows {
        vec![
            (OsString::from("python3"), Vec::new()),
            (OsString::from("python"), Vec::new()),
            (OsString::from("py"), vec!["-3"]),
        ]
    } else {
        vec![(OsString::from("python3"), Vec::new())]
    }
}

fn available_with(
    env_override: Option<OsString>,
    is_windows: bool,
    mut probe: impl FnMut(&OsStr, &[&str]) -> bool,
) -> bool {
    candidates(env_override, is_windows)
        .into_iter()
        .any(|(program, prefix_args)| probe(program.as_os_str(), &prefix_args))
}

fn probe_candidate(program: &OsStr, prefix_args: &[&str], timeout: Duration) -> bool {
    let mut command = Command::new(program);
    command
        .args(prefix_args)
        .args(["-c", PROBE_CODE])
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        command.creation_flags(CREATE_NO_WINDOW);
    }

    let Ok(mut child) = command.spawn() else {
        return false;
    };

    let deadline = Instant::now() + timeout;
    loop {
        match child.try_wait() {
            Ok(Some(status)) => return status.success(),
            Ok(None) => {
                if Instant::now() >= deadline {
                    break;
                }
                thread::sleep(Duration::from_millis(25));
            }
            Err(_) => break,
        }
    }
    let _ = child.kill();
    let _ = child.wait();
    false
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn windows_candidates_probe_python3_python_then_py_3() {
        let mut probed: Vec<(String, Vec<String>)> = Vec::new();
        let ok = available_with(None, true, |program, args| {
            probed.push((
                program.to_string_lossy().into_owned(),
                args.iter().map(|arg| (*arg).to_string()).collect(),
            ));
            program == OsStr::new("py") && args == ["-3"]
        });
        assert!(ok);
        assert_eq!(
            probed,
            vec![
                ("python3".to_string(), vec![]),
                ("python".to_string(), vec![]),
                ("py".to_string(), vec!["-3".to_string()]),
            ]
        );
    }

    #[test]
    fn windows_stops_on_first_working_candidate() {
        let mut probed: Vec<String> = Vec::new();
        let ok = available_with(None, true, |program, _| {
            probed.push(program.to_string_lossy().into_owned());
            program == OsStr::new("python")
        });
        assert!(ok);
        assert_eq!(probed, vec!["python3".to_string(), "python".to_string()]);
    }

    #[test]
    fn env_override_takes_precedence_without_fallback() {
        let mut probed: Vec<(String, Vec<String>)> = Vec::new();
        let ok = available_with(Some(OsString::from("custom-python")), true, |program, args| {
            probed.push((
                program.to_string_lossy().into_owned(),
                args.iter().map(|arg| (*arg).to_string()).collect(),
            ));
            false
        });
        assert!(!ok);
        assert_eq!(probed, vec![("custom-python".to_string(), vec![])]);
    }

    #[test]
    fn empty_env_override_falls_back_to_default_candidates() {
        let mut probed: Vec<String> = Vec::new();
        let ok = available_with(Some(OsString::new()), true, |program, _| {
            probed.push(program.to_string_lossy().into_owned());
            false
        });
        assert!(!ok);
        assert_eq!(
            probed,
            vec![
                "python3".to_string(),
                "python".to_string(),
                "py".to_string(),
            ]
        );
    }

    #[test]
    fn macos_candidates_probe_only_python3() {
        let mut probed: Vec<String> = Vec::new();
        let ok = available_with(None, false, |program, _| {
            probed.push(program.to_string_lossy().into_owned());
            false
        });
        assert!(!ok);
        assert_eq!(probed, vec!["python3".to_string()]);
    }

    #[test]
    fn missing_executable_probe_returns_false() {
        assert!(!probe_candidate(
            OsStr::new("werkschaft-no-such-python-interpreter-9f8e7d"),
            &[],
            Duration::from_millis(200),
        ));
    }

    #[test]
    fn slow_probe_is_killed_at_timeout() {
        let started = Instant::now();
        #[cfg(windows)]
        let ok = probe_candidate(
            OsStr::new("cmd"),
            &["/C", "ping -n 6 127.0.0.1 >nul &"],
            Duration::from_millis(150),
        );
        #[cfg(not(windows))]
        let ok = probe_candidate(OsStr::new("sleep"), &["5"], Duration::from_millis(150));
        assert!(!ok);
        assert!(started.elapsed() < Duration::from_secs(2));
    }
}
