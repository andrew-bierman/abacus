use std::process::Command;

fn abacus() -> Command {
    let mut cmd = Command::new(env!("CARGO_BIN_EXE_abacus"));
    cmd.env_remove("ABACUS_DEMO");
    cmd
}

#[test]
fn without_demo_refuses_to_open_the_tui() {
    let out = abacus().arg("tui").output().expect("run abacus");
    assert!(!out.status.success(), "status: {:?}", out.status);
    assert!(out.stdout.is_empty(), "stdout: {}", String::from_utf8_lossy(&out.stdout));
    let err = String::from_utf8_lossy(&out.stderr);
    assert!(err.contains("real data is not ported yet"), "stderr: {err}");
    assert!(err.contains("--demo"), "stderr: {err}");
}

#[test]
fn demo_flag_and_env_bypass_the_no_data_gate() {
    let out = abacus()
        .args(["tui", "--demo", "--tab", "not-a-tab"])
        .output()
        .expect("run abacus");
    assert_eq!(out.status.code(), Some(2), "status: {:?}", out.status);
    let err = String::from_utf8_lossy(&out.stderr);
    assert!(err.contains("--tab takes"), "stderr: {err}");
    assert!(!err.contains("real data is not ported yet"), "stderr: {err}");

    let out = abacus()
        .env("ABACUS_DEMO", "1")
        .args(["tui", "--tab", "not-a-tab"])
        .output()
        .expect("run abacus");
    assert_eq!(out.status.code(), Some(2), "status: {:?}", out.status);
    let err = String::from_utf8_lossy(&out.stderr);
    assert!(err.contains("--tab takes"), "stderr: {err}");
    assert!(!err.contains("real data is not ported yet"), "stderr: {err}");
}
