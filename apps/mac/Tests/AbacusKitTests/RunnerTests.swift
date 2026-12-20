import Foundation
import Testing
@testable import AbacusKit

@Suite struct SanitizeTests {
    @Test func stripsBidiZeroWidthAndControls() {
        #expect(Sanitize.line("a\u{202E}b\u{200B}c\u{FEFF}d\u{0}e\u{1B}[31mf") == "abcde[31mf")
        #expect(Sanitize.line("x\u{2066}y\u{2069}z\u{061C}") == "xyz")
    }
    @Test func newlinesFlattenOnOneLineAndStayInMultiline() {
        #expect(Sanitize.line("a\nb\tc\r\nd") == "a b c  d")
        #expect(Sanitize.text("a\nb\tc\u{2028}d\u{0}", multiline: true) == "a\nb\tc\nd")
    }
    @Test func ordinaryTextIsUntouched() {
        let s = "Ünïcode ✓ 日本語 🚀 שלום"
        #expect(Sanitize.line(s) == s)
    }
}

@Suite struct RunnerTests {
    /// A throwaway "abacus" shell script in a temp dir.
    func script(_ body: String) throws -> (CLIRunner, URL) {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("abacus-mac-test-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let f = dir.appendingPathComponent("abacus")
        try ("#!/bin/sh\n" + body).write(to: f, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: f.path)
        let base = ["HOME": dir.path, "XDG_DATA_HOME": dir.path + "/d", "LC_ALL": "C", "LANG": "en_US.UTF-8", "SECRET_TOKEN": "s",
                    "DYLD_INSERT_LIBRARIES": "/x", "ABACUS_BD_BIN": "/evil", "ABACUS_LAMBE_BIN": "/evil", "BASH_ENV": "/x", "ENV": "/x",
                    "LD_PRELOAD": "/x", "BOARD_TOKEN": "t", "PATH": "/opt/evil"]
        return (CLIRunner(locator: .init(configuredPath: f.path, bundleURL: nil), baseEnvironment: base, maxOutputBytes: 4096), dir)
    }

    @Test func environmentIsScrubbedToTheAllowlist() async throws {
        let (r, dir) = try script("env | sort\n")
        defer { try? FileManager.default.removeItem(at: dir) }
        let out = try await r.run(.init(arguments: [], trackerDir: "/tmp/tracker", deadline: 10))
        let env = Dictionary(uniqueKeysWithValues: String(decoding: out.stdout, as: UTF8.self).split(separator: "\n").compactMap { l -> (String, String)? in
            guard let i = l.firstIndex(of: "=") else { return nil }
            return (String(l[..<i]), String(l[l.index(after: i)...]))
        })
        #expect(env["PATH"] == "/usr/bin:/bin:/usr/sbin:/sbin")
        #expect(env["ABACUS_BD_DIR"] == "/tmp/tracker")
        #expect(env["HOME"] == dir.path && env["LC_ALL"] == "C" && env["XDG_DATA_HOME"] == dir.path + "/d")
        for bad in ["SECRET_TOKEN", "DYLD_INSERT_LIBRARIES", "ABACUS_BD_BIN", "ABACUS_LAMBE_BIN", "BASH_ENV", "ENV", "LD_PRELOAD", "BOARD_TOKEN"] {
            #expect(env[bad] == nil, "\(bad) leaked")
        }
    }

    /// A command that prints and exits at once must hand back everything it printed, however busy the machine is (the output
    /// came back empty once on CI: the exit was reported while the last read of the pipe was still in flight).
    @Test func aFastCommandNeverLosesItsOutputUnderLoad() async throws {
        let (r, dir) = try script("echo out-line; echo err-line >&2\n")
        defer { try? FileManager.default.removeItem(at: dir) }
        let bad = await withTaskGroup(of: Bool.self) { group in
            var failures = 0, running = 0
            for _ in 0..<400 {
                if running == 24 { if await group.next() == false { failures += 1 }; running -= 1 }
                group.addTask {
                    guard let out = try? await r.run(.init(arguments: [], deadline: 30)) else { return false }
                    return String(decoding: out.stdout, as: UTF8.self) == "out-line\n" && out.stderr == "err-line\n"
                }
                running += 1
            }
            for await ok in group where !ok { failures += 1 }
            return failures
        }
        #expect(bad == 0, "\(bad) of 400 runs lost output")
    }

    @Test func argumentsArePassedVerbatimWithoutAShell() async throws {
        let (r, dir) = try script("for a in \"$@\"; do printf '%s\\n' \"$a\"; done\n")
        defer { try? FileManager.default.removeItem(at: dir) }
        let tricky = "a b; rm -rf / $(x) 'q' \"d\""
        let out = try await r.run(.init(arguments: ["x", tricky], deadline: 10))
        #expect(String(decoding: out.stdout, as: UTF8.self) == "x\n\(tricky)\n")
    }

    @Test func nonZeroExitIsAResultWithStderr() async throws {
        let (r, dir) = try script("echo oops >&2; exit 3\n")
        defer { try? FileManager.default.removeItem(at: dir) }
        let out = try await r.run(.init(arguments: [], deadline: 10))
        #expect(out.exitCode == 3 && out.stderr == "oops\n" && out.stdout.isEmpty)
    }

    /// Behavior only: the run reports the deadline and the child is really gone. No wall-clock ceiling: on a loaded
    /// runner the kill and the pipe drain can take many seconds, so a hang is caught by the time limit instead.
    /// `exec sleep` keeps the script's pid the sleeper's pid. A plain `sleep 30` child survives SIGTERM to `sh`,
    /// keeps the pipes open, and delays the drain by its whole lifetime.
    @Test(.timeLimit(.minutes(2))) func deadlineKillsTheProcess() async throws {
        let (r, dir) = try script("echo $$ > \"$HOME/pid\"\nexec sleep 30\n")
        defer { try? FileManager.default.removeItem(at: dir) }
        do { _ = try await r.run(.init(arguments: [], deadline: 2)); Issue.record("should time out") } catch {
            #expect(error as? AbacusError == .timedOut(seconds: 2))
        }
        // If the box was so loaded that the shell never started before the deadline, there is no pid to check.
        guard let text = try? String(contentsOf: dir.appendingPathComponent("pid"), encoding: .utf8),
              let pid = Int32(text.trimmingCharacters(in: .whitespacesAndNewlines)) else { return }
        #expect(kill(pid, 0) == -1 && errno == ESRCH, "child \(pid) is still alive")
    }

    @Test func oversizedOutputKillsTheProcess() async throws {
        let (r, dir) = try script("yes aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n")
        defer { try? FileManager.default.removeItem(at: dir) }
        do { _ = try await r.run(.init(arguments: [], deadline: 20)); Issue.record("should overflow") } catch {
            #expect(error as? AbacusError == .outputTooLarge(limit: 4096))
        }
    }

    @Test(.timeLimit(.minutes(2))) func cancellationKillsTheProcess() async throws {
        let (r, dir) = try script("exec sleep 30\n")
        defer { try? FileManager.default.removeItem(at: dir) }
        let task = Task { try await r.run(.init(arguments: [], deadline: 60)) }
        try await Task.sleep(for: .milliseconds(300))
        task.cancel()
        do { _ = try await task.value; Issue.record("should cancel") } catch { #expect(error is CancellationError) }
    }

    @Test func signalDeathIsCrashedNotAResult() async throws {
        let (r, dir) = try script("kill -9 $$\n")
        defer { try? FileManager.default.removeItem(at: dir) }
        do { _ = try await r.run(.init(arguments: [], deadline: 10)); Issue.record("should throw") } catch {
            #expect(error as? AbacusError == .crashed(signal: 9))
        }
    }

    @Test func stdinIsClosedSoNothingCanPrompt() async throws {
        let (r, dir) = try script("cat\n")
        defer { try? FileManager.default.removeItem(at: dir) }
        let out = try await r.run(.init(arguments: [], deadline: 5))
        #expect(out.stdout.isEmpty)
    }
}

@Suite struct LocatorTests {
    @Test func bundleHelperPathIsContentsHelpers() {
        #expect(BinaryLocator.bundledHelper(in: URL(fileURLWithPath: "/Apps/X.app")).path == "/Apps/X.app/Contents/Helpers/abacus")
    }
    @Test func missingBinaryIsAMappedErrorAndPATHIsNeverSearched() {
        // `sh` exists on PATH; naming it without a path must not find it.
        let l = BinaryLocator(configuredPath: "sh", bundleURL: nil)
        #expect(throws: AbacusError.binaryNotFound(searched: ["sh"])) { try l.resolve() }
        #expect(throws: AbacusError.binaryNotFound(searched: [])) { try BinaryLocator(configuredPath: nil, bundleURL: nil).resolve() }
    }
    @Test func aBadConfiguredPathDoesNotFallBackToTheBundle() {
        let l = BinaryLocator(configuredPath: "/nonexistent/abacus", bundleURL: URL(fileURLWithPath: "/bin"))
        #expect(throws: AbacusError.binaryNotFound(searched: ["/nonexistent/abacus"])) { try l.resolve() }
    }
    @Test func aDirectoryIsNotABinary() {
        #expect(throws: AbacusError.self) { try BinaryLocator(configuredPath: "/usr/bin", bundleURL: nil).resolve() }
    }
}
