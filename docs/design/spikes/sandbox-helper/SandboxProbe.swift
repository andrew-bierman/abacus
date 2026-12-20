// Throwaway probe, not the real app. Runs a battery inside the App Sandbox and writes one line per
// check to stdout and to <container>/Data/probe.log. Phases: "base" (no grants), "picked" (a folder
// handed over by LaunchServices, `open -a`), "bookmark" (the saved security-scoped bookmark).
import AppKit

let realHome = String(cString: getpwuid(getuid())!.pointee.pw_dir)
let logURL = URL(fileURLWithPath: NSHomeDirectory()).appendingPathComponent("probe.log")
func out(_ s: String) {
    print(s); fflush(stdout)
    if let h = try? FileHandle(forWritingTo: logURL) { h.seekToEndOfFile(); h.write((s + "\n").data(using: .utf8)!); try? h.close() }
    else { try? (s + "\n").write(to: logURL, atomically: true, encoding: .utf8) }
}
func clip(_ s: String, _ n: Int = 160) -> String {
    let t = s.replacingOccurrences(of: "\n", with: "\\n"); return t.count > n ? String(t.prefix(n)) + "..." : t
}
func report(_ name: String, _ ok: Bool, _ detail: String) { out("\(ok ? "ALLOWED" : "DENIED ") \(name): \(clip(detail))") }

struct Ran { var status: Int32; var out: String; var err: String; var launchError: String? }
func run(_ path: String, _ args: [String], env: [String: String] = [:], stdin: String? = nil, timeout: Double = 15, cwd: String? = nil) -> Ran {
    let p = Process(); p.executableURL = URL(fileURLWithPath: path); p.arguments = args
    if let c = cwd { p.currentDirectoryURL = URL(fileURLWithPath: c) }
    var e = ProcessInfo.processInfo.environment; for (k, v) in env { e[k] = v }; p.environment = e
    let o = Pipe(), er = Pipe(), i = Pipe(); p.standardOutput = o; p.standardError = er; p.standardInput = i
    do { try p.run() } catch { return Ran(status: -1, out: "", err: "", launchError: "\(error)") }
    if let s = stdin { i.fileHandleForWriting.write(s.data(using: .utf8)!) }
    try? i.fileHandleForWriting.close()
    let g = DispatchGroup(); g.enter(); DispatchQueue.global().async { p.waitUntilExit(); g.leave() }
    if g.wait(timeout: .now() + timeout) == .timedOut { p.terminate() }
    let od = o.fileHandleForReading.readDataToEndOfFile(), ed = er.fileHandleForReading.readDataToEndOfFile()
    return Ran(status: p.terminationStatus, out: String(decoding: od, as: UTF8.self), err: String(decoding: ed, as: UTF8.self), launchError: nil)
}
func ran(_ name: String, _ r: Ran, expectOut: String? = nil) {
    if let le = r.launchError { report(name, false, "launch failed: \(le)"); return }
    let good = r.status == 0 && (expectOut == nil || r.out.contains(expectOut!))
    report(name, good, "exit \(r.status) out=\(clip(r.out, 100)) err=\(clip(r.err, 100))")
}

let bundle = Bundle.main.bundleURL
let helper = bundle.appendingPathComponent("Contents/Helpers/abacus").path
let appHome = URL(fileURLWithPath: NSHomeDirectory()).appendingPathComponent("abacus-home").path
let hEnv = ["ABACUS_HOME": appHome, "ABACUS_TOOLS_DIR": appHome + "/tools"]

func base() {
    out("== phase base: no grants. realHome=\(realHome) container=\(NSHomeDirectory())")
    ran("helper: run bundled Helpers/abacus version", run(helper, ["version"], env: hEnv))
    let req = #"{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol_version":1,"client":{"name":"SandboxProbe","version":"0"}}}"# + "\n"
        + #"{"jsonrpc":"2.0","id":2,"method":"tasks.list","params":{"limit":2}}"# + "\n"
    let s = run(helper, ["serve", "--stdio", "--demo"], env: hEnv, stdin: req)
    ran("helper: abacus serve --stdio --demo answers JSON-RPC", s, expectOut: #""id":2"#)
    out("   serve stdout lines: \(s.out.split(separator: "\n").count)")
    ran("helper: abacus where --json (which home does it pick)", run(helper, ["where", "--json"], env: [:]))
    // file access, no grant
    for d in ["Code", ".abacus", "Documents", "Library/Application Support"] {
        let p = realHome + "/" + d
        do { let n = try FileManager.default.contentsOfDirectory(atPath: p).count; report("app: list real ~/\(d)", true, "\(n) entries") }
        catch { report("app: list real ~/\(d)", false, "\(error.localizedDescription)") }
    }
    ran("child /bin/ls real ~/Code", run("/bin/ls", [realHome + "/Code"]))
    // exec
    ran("exec system /usr/bin/true", run("/usr/bin/true", []))
    ran("exec system /bin/zsh -c", run("/bin/zsh", ["-c", "echo hi"]), expectOut: "hi")
    ran("exec /usr/bin/git --version", run("/usr/bin/git", ["--version"]))
    let tmp = NSTemporaryDirectory() + "extracted"
    try? FileManager.default.removeItem(atPath: tmp)
    do {
        try FileManager.default.copyItem(atPath: helper, toPath: tmp)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: tmp)
        report("write+chmod a copy of the helper into the container", true, tmp)
        ran("exec the extracted copy (same ad-hoc signature, in container tmp)", run(tmp, ["version"], env: hEnv))
    } catch { report("copy helper into container", false, "\(error)") }
    var pid: pid_t = 0; let rc = posix_spawn(&pid, tmp, nil, nil, [strdup(tmp), nil], environ)
    report("posix_spawn the extracted copy (errno)", rc == 0, "rc=\(rc) \(String(cString: strerror(rc)))")
    if rc == 0 { var st: Int32 = 0; waitpid(pid, &st, 0) }
    let tool2 = bundle.appendingPathComponent("Contents/Helpers/tool2").path
    ran("exec 2nd bundled tool (copy of /usr/bin/true signed inherit) from a /bin/zsh child", run("/bin/zsh", ["-c", "'" + tool2 + "'; echo rc=$?"]), expectOut: "rc=0")
    let echoCopy = NSTemporaryDirectory() + "echo-copy"
    try? FileManager.default.removeItem(atPath: echoCopy)
    if (try? FileManager.default.copyItem(atPath: "/bin/echo", toPath: echoCopy)) != nil {
        ran("exec a copied system binary (apple-signed) from container tmp", run(echoCopy, ["x"]))
    }
    // network
    let sem = DispatchSemaphore(value: 0); var net = "no answer"; var netOK = false
    var rq = URLRequest(url: URL(string: "https://example.com")!); rq.timeoutInterval = 8
    URLSession.shared.dataTask(with: rq) { d, r, e in
        if let r = r as? HTTPURLResponse { net = "HTTP \(r.statusCode)"; netOK = true } else { net = "\(e?.localizedDescription ?? "?")" }
        sem.signal() }.resume()
    _ = sem.wait(timeout: .now() + 12)
    report("app: outbound HTTPS to example.com", netOK, net)
    ran("child: /usr/bin/curl -sI https://example.com", run("/usr/bin/curl", ["-sI", "-m", "8", "https://example.com"]))
    // sockets
    let inC = NSTemporaryDirectory() + "t.sock"
    report("unix socket bind in container tmp", bindSock(inC), inC)
    report("unix socket bind in /tmp (outside container)", bindSock("/tmp/abacus-probe.sock"), "/tmp")
    // apple events / terminal
    var errDict: NSDictionary?
    let sc = NSAppleScript(source: "tell application \"Finder\" to count windows")
    let res = sc?.executeAndReturnError(&errDict)
    report("AppleScript to Finder (no apple-events entitlement)", errDict == nil, errDict.map { "\($0["NSAppleScriptErrorMessage"] ?? $0)" } ?? "\(String(describing: res))")
    ran("child: /usr/bin/osascript -e Finder count windows", run("/usr/bin/osascript", ["-e", "tell application \"Finder\" to count windows"]))
}
func bindSock(_ path: String) -> Bool {
    unlink(path); let fd = socket(AF_UNIX, SOCK_STREAM, 0); defer { close(fd); unlink(path) }
    var a = sockaddr_un(); a.sun_family = sa_family_t(AF_UNIX)
    _ = withUnsafeMutablePointer(to: &a.sun_path) { $0.withMemoryRebound(to: CChar.self, capacity: 104) { strncpy($0, path, 103) } }
    return withUnsafePointer(to: &a) { $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { bind(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size)) } } == 0
}
func folderChecks(_ label: String, _ url: URL) {
    let p = url.path
    do { let n = try FileManager.default.contentsOfDirectory(atPath: p); report("\(label): app lists granted folder", true, n.joined(separator: ",")) }
    catch { report("\(label): app lists granted folder", false, "\(error.localizedDescription)") }
    ran("\(label): child /bin/ls granted folder", run("/bin/ls", [p]))
    ran("\(label): helper abacus config set roots <folder>", run(helper, ["config", "set", "roots", p], env: hEnv))
    ran("\(label): helper abacus workspaces --json (scans roots)", run(helper, ["workspaces", "--json"], env: hEnv))
    let wp = p + "/probe-write-test.txt"
    report("\(label): app writes a file into granted folder", FileManager.default.createFile(atPath: wp, contents: Data("x".utf8)), wp)
    ran("\(label): child /usr/bin/touch in granted folder", run("/usr/bin/touch", [p + "/probe-touch.txt"]))
    let bd = bundle.appendingPathComponent("Contents/Helpers/bd").path
    if FileManager.default.fileExists(atPath: bd) {
        ran("\(label): bundled bd --readonly export in granted tracker", run(bd, ["--readonly", "export"], env: ["HOME": NSHomeDirectory()], timeout: 30, cwd: p))
        ran("\(label): bundled bd create (a write) in granted tracker", run(bd, ["create", "from sandbox", "--json"], env: ["HOME": NSHomeDirectory(), "BEADS_ACTOR": "probe"], timeout: 30, cwd: p))
        ran("\(label): abacus helper tasks list --json --tracker (bd via ABACUS_BD_DIR, bd on PATH=Helpers)", run(helper, ["tasks", "list", "--json"], env: hEnv.merging(["ABACUS_BD_DIR": p, "PATH": bundle.appendingPathComponent("Contents/Helpers").path + ":/usr/bin:/bin"]) { $1 }, timeout: 30, cwd: p))
    }
    ran("\(label): child /bin/ls parent of granted folder", run("/bin/ls", [url.deletingLastPathComponent().path]))
}
func saveBookmark(_ url: URL) {
    do {
        let b = try url.bookmarkData(options: .withSecurityScope, includingResourceValuesForKeys: nil, relativeTo: nil)
        UserDefaults.standard.set(b, forKey: "bookmark"); UserDefaults.standard.synchronize()
        report("create + persist security-scoped bookmark", true, "\(b.count) bytes")
    } catch { report("create security-scoped bookmark", false, "\(error)") }
}
func fromBookmark() {
    out("== phase bookmark: fresh process, no open-document grant")
    guard let b = UserDefaults.standard.data(forKey: "bookmark") else { out("no bookmark saved"); return }
    var stale = false
    guard let url = try? URL(resolvingBookmarkData: b, options: .withSecurityScope, relativeTo: nil, bookmarkDataIsStale: &stale) else { report("resolve bookmark", false, "failed"); return }
    report("resolve bookmark", true, url.path + (stale ? " (stale)" : ""))
    do { _ = try FileManager.default.contentsOfDirectory(atPath: url.path); report("list WITHOUT startAccessing", true, "") } catch { report("list WITHOUT startAccessing", false, "\(error.localizedDescription)") }
    let started = url.startAccessingSecurityScopedResource(); out("startAccessingSecurityScopedResource -> \(started)")
    folderChecks("bookmark", url)
    url.stopAccessingSecurityScopedResource()
    ran("bookmark: child /bin/ls AFTER stopAccessing", run("/bin/ls", [url.path]))
}

final class D: NSObject, NSApplicationDelegate {
    var urls: [URL] = []
    func application(_ app: NSApplication, open u: [URL]) { urls += u }
    func applicationDidFinishLaunching(_ n: Notification) {
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
            let phase = ProcessInfo.processInfo.environment["PROBE_PHASE"] ?? CommandLine.arguments.dropFirst().first ?? ""
            if phase == "base" { base() }
            if let u = self.urls.first { out("== phase picked: folder delivered by LaunchServices (open -a)"); folderChecks("picked", u); saveBookmark(u) }
            if phase == "bookmark" { fromBookmark() }
            out("== done"); NSApp.terminate(nil)
        }
    }
}
let app = NSApplication.shared; let d = D(); app.delegate = d; app.setActivationPolicy(.accessory); app.run()
