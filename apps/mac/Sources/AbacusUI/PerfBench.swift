import AbacusKit
import Foundation

/// A launch benchmark for scale: `Abacus --perf-bench=/path/out.json` watches the app open on its own data, then runs a fixed
/// sequence of view changes through the model and writes the timings as JSON, and quits. It exists to put numbers on
/// "the app feels instant at 20,000 tasks and 100 projects" (budgets: docs/scale.md) on a Mac where nothing can click.
///
/// What it measures is the app's own work on the main actor around each step: the time until a screen has data, and how long
/// the main actor was kept from running a 5 ms heartbeat while the step ran and the views drew (the stall; a stall over 16 ms
/// is a dropped frame). It does not replace Instruments; it is the number that stays comparable between builds.
@MainActor
public enum PerfBench {
    /// The path the report goes to, from `--perf-bench=PATH`; nil when the benchmark was not asked for.
    public static func requested(_ arguments: [String] = CommandLine.arguments) -> String? {
        arguments.first { $0.hasPrefix("--perf-bench=") }.map { String($0.dropFirst("--perf-bench=".count)) }
    }

    public struct Step: Codable, Equatable, Sendable {
        public var name: String
        /// Milliseconds from the start of the step until the screen had its data.
        public var ms: Double
        /// The longest time the main actor was kept from running the heartbeat during the step, in milliseconds.
        public var worstStallMS: Double
    }

    public struct Report: Codable, Equatable, Sendable {
        public var steps: [Step]
        public var tasksShown: Int
        public var tasksMatched: Int
    }

    /// Measures the stalls of the main actor: a heartbeat that asks to run every 5 ms and notes how late it ran.
    @MainActor final class Heartbeat {
        private var task: Task<Void, Never>?
        private(set) var worst: Double = 0
        func start() {
            worst = 0
            task = Task { @MainActor [weak self] in
                let clock = ContinuousClock()
                var last = clock.now
                while !Task.isCancelled {
                    try? await Task.sleep(for: .milliseconds(5))
                    let now = clock.now
                    let late = (now - last - .milliseconds(5)).milliseconds
                    if late > (self?.worst ?? 0) { self?.worst = late }
                    last = now
                }
            }
        }
        func stop() -> Double { task?.cancel(); task = nil; return worst }
    }

    /// Each step as it finishes, on stderr, so a run that never ends shows where it stopped.
    static func log(_ s: Step) {
        FileHandle.standardError.write(Data("perf-bench \(s.name): \(Int(s.ms)) ms, worst stall \(Int(s.worstStallMS)) ms\n".utf8))
    }

    /// Waits until `done` holds, polling every 5 ms, up to `limit`.
    static func wait(limit: Duration = .seconds(300), until done: () -> Bool) async {
        let clock = ContinuousClock(), start = clock.now
        while !done(), clock.now - start < limit { try? await Task.sleep(for: .milliseconds(5)) }
    }

    /// Runs the sequence on a model that is opening (the app has called `launch`), then writes the report.
    public static func run(model: AppModel, to path: String) async {
        let clock = ContinuousClock(), beat = Heartbeat()
        var steps: [Step] = []
        func measure(_ name: String, _ work: () async -> Void) async {
            beat.start()
            let t0 = clock.now
            await work()
            steps.append(Step(name: name, ms: (clock.now - t0).milliseconds, worstStallMS: beat.stop()))
            log(steps[steps.count - 1])
        }

        // opening: the time until the first rows (a partial read or the saved copy) and until the whole first page
        beat.start()
        let t0 = clock.now
        await wait { model.tasks.value != nil }
        steps.append(Step(name: "first rows", ms: (clock.now - t0).milliseconds, worstStallMS: beat.worst))
        log(steps[0])
        // the Agents screen opened while the first read of every project is still running: its own read must not wait for it
        if model.tasks.isLoading {
            beat.start()
            let a0 = clock.now
            model.selection = .agents
            await model.agents.refresh(joining: true)
            steps.append(Step(name: "agents during first read", ms: (clock.now - a0).milliseconds, worstStallMS: beat.stop()))
            log(steps[steps.count - 1])
            model.selection = .tasks
            beat.start()
        }
        await wait { model.tasks.value != nil && !model.tasks.isPartial && !model.tasks.isLoading }
        steps.append(Step(name: "whole first page", ms: (clock.now - t0).milliseconds, worstStallMS: beat.stop()))
        log(steps[steps.count - 1])

        // a typed filter, a sort, a preset, a screen change: each as the toolbar does it (a view change, an old read accepted)
        for (i, q) in ["a", "ab", "abc", ""].enumerated() {
            await measure("filter keystroke \(i + 1)") { model.searchText = q; await model.viewChanged() }
        }
        await measure("sort by priority") { model.sort = "priority"; await model.viewChanged() }
        await measure("sort reversed") { model.reverse = true; await model.viewChanged() }
        await measure("preset all") { model.preset = "all"; await model.viewChanged() }
        await measure("show more (next page)") { await model.showMoreTasks() }
        // a screen change reads what the screen shows the way the window does (`refreshCurrent`: a read of every project is
        // not reused for Tasks), not the way a filter does
        for (name, section) in [("board", AppSection.board), ("agents", .agents), ("kanban", .kanban), ("tasks", .tasks)] {
            await measure("section: \(name)") { model.selection = section; await model.refreshCurrent() }
        }

        let r = Report(steps: steps, tasksShown: model.tasks.value?.rows.count ?? 0, tasksMatched: model.tasks.value?.matched ?? 0)
        let enc = JSONEncoder()
        enc.outputFormatting = [.prettyPrinted, .sortedKeys]
        if let data = try? enc.encode(r) { try? data.write(to: URL(fileURLWithPath: path), options: .atomic) }
    }
}

private extension Duration {
    var milliseconds: Double { Double(components.seconds) * 1000 + Double(components.attoseconds) / 1e15 }
}
