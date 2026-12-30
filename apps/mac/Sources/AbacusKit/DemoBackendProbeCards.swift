import Foundation

extension DemoBackend {
    /// Pure generator for deterministic demo `abacus.card.v1` probe cards used by Demo Mode and SwiftUI previews.
    public static func demoProbeCards(tick: Int, now: Date = Date()) -> [ProbeCardPayload] {
        let collectedAt = ProbeRFC3339.format(now)
        let phase = tick % 12
        let fiveHourPct = Double(42 + phase * 4)
        let sevenDayPct = Double(31 + (tick % 8) * 3)
        let spendToday = 14.20 + Double(tick % 10) * 1.15
        let burnRate = 2.40 + Double(phase % 4) * 0.35
        let hourlyTokens: [Double] = (0..<8).map { idx in
            Double(18 + ((idx + tick) * 7) % 34)
        }
        let buildSecs: [Double] = (0..<7).map { idx in
            Double(115 + ((idx * 13 + tick * 5) % 45))
        }
        let queueDepth = 2 + (tick % 4)
        let runnerSaturation = Double(54 + (tick % 7) * 5)

        let quotaCard = ProbeCardPayload(
            id: "demo-macmini-quota-spend",
            title: "AI Quota & Spend",
            subtitle: "Claude & Codex pace",
            icon: "gauge.with.dots.needle.67percent",
            tone: fiveHourPct >= 80 ? "warn" : "ok",
            probe: "cswap",
            source: "in-process demo",
            host: "macmini",
            collectedAt: collectedAt,
            ttlSeconds: 30,
            stale: false,
            blocks: [
                ProbeCardBlock(
                    type: .stat,
                    id: "spend-today",
                    label: "Today",
                    value: String(format: "$%.2f", spendToday),
                    delta: String(format: "+$%.2f/h", burnRate),
                    hint: "Within daily budget",
                    tone: "accent"
                ),
                ProbeCardBlock(
                    type: .stat,
                    id: "active-harnesses",
                    label: "Active Harnesses",
                    value: "3",
                    unit: "online",
                    tone: "ok"
                ),
                ProbeCardBlock(
                    type: .progress,
                    label: "Claude 5h Window",
                    display: "\(Int(fiveHourPct))% used",
                    hint: "Resets in 2h 14m",
                    tone: fiveHourPct >= 80 ? "warn" : "ok",
                    progress: fiveHourPct,
                    max: 100
                ),
                ProbeCardBlock(
                    type: .progress,
                    label: "Codex 7d Window",
                    display: "\(Int(sevenDayPct))% used",
                    tone: "ok",
                    progress: sevenDayPct,
                    max: 100
                ),
                ProbeCardBlock(
                    type: .sparkline,
                    label: "Token Velocity",
                    unit: "k/min",
                    hint: "Last 8 intervals",
                    tone: "accent",
                    min: 0,
                    max: 60,
                    values: hourlyTokens
                ),
                ProbeCardBlock(
                    type: .kvList,
                    items: [
                        ProbeCardKVItem(key: "Endpoint", value: "https://macmini.demo.ts.net:7337", copyable: true),
                        ProbeCardKVItem(key: "Profile", value: "max-20x", tone: "ok"),
                    ]
                ),
            ],
            actions: [
                ProbeCardAction(
                    kind: .copy,
                    label: "Copy endpoint",
                    icon: "doc.on.doc",
                    value: "https://macmini.demo.ts.net:7337"
                ),
                ProbeCardAction(
                    kind: .refresh,
                    label: "Refresh quota",
                    icon: "arrow.clockwise",
                    target: "cswap"
                ),
            ]
        )

        let fleetCard = ProbeCardPayload(
            id: "demo-nucbox-fleet",
            title: "Runner & Container Fleet",
            subtitle: "4 supervised services",
            icon: "shippingbox",
            tone: "ok",
            probe: "docker",
            source: "in-process demo",
            host: "nucbox",
            collectedAt: collectedAt,
            ttlSeconds: 30,
            stale: false,
            blocks: [
                ProbeCardBlock(
                    type: .badge,
                    label: "Healthy",
                    text: "0 container restarts in 24h",
                    icon: "checkmark.circle.fill",
                    tone: "ok"
                ),
                ProbeCardBlock(
                    type: .table,
                    columns: [
                        ProbeCardTableColumn(key: "service", label: "Service", align: .left),
                        ProbeCardTableColumn(key: "state", label: "State", align: .center),
                        ProbeCardTableColumn(key: "cpu", label: "CPU", align: .right),
                    ],
                    rows: [
                        ["abacus-serve", "running", "\(4 + (tick % 3)).1%"],
                        ["rex-probes", "running", "\(1 + (tick % 2)).4%"],
                        ["runner-pool", "running", "\(22 + phase).8%"],
                        ["postgres", "running", "1.2%"],
                    ]
                ),
                ProbeCardBlock(
                    type: .section,
                    title: "Host Runtime",
                    subtitle: "Tailscale MagicDNS",
                    icon: "server.rack",
                    collapsible: true,
                    collapsed: false,
                    blocks: [
                        ProbeCardBlock(
                            type: .kvList,
                            items: [
                                ProbeCardKVItem(key: "Address", value: "nucbox.demo.ts.net", copyable: true),
                                ProbeCardKVItem(key: "Kernel", value: "Linux 6.12 LTS"),
                            ]
                        ),
                    ]
                ),
            ],
            actions: [
                ProbeCardAction(
                    kind: .openURL,
                    label: "Open docs",
                    icon: "arrow.up.right.square",
                    url: "https://github.com/andrew-bierman/abacus"
                ),
            ]
        )

        let ciCard = ProbeCardPayload(
            id: "demo-hetzner-ci",
            title: "CI & Deploy Pulse",
            subtitle: "GitHub Actions queue",
            icon: "bolt.horizontal.circle",
            tone: runnerSaturation >= 80 ? "warn" : "info",
            probe: "github-actions",
            source: "in-process demo",
            host: "hetzner-1",
            collectedAt: collectedAt,
            ttlSeconds: 60,
            stale: false,
            blocks: [
                ProbeCardBlock(
                    type: .stat,
                    id: "green-rate",
                    label: "Pass Rate",
                    value: "98.4%",
                    tone: "ok"
                ),
                ProbeCardBlock(
                    type: .stat,
                    id: "queue-depth",
                    label: "Queued Jobs",
                    value: "\(queueDepth)",
                    tone: queueDepth >= 4 ? "warn" : "neutral"
                ),
                ProbeCardBlock(
                    type: .progress,
                    label: "Runner Saturation",
                    display: "\(Int(runnerSaturation))%",
                    progress: runnerSaturation,
                    max: 100
                ),
                ProbeCardBlock(
                    type: .sparkline,
                    label: "Median Build",
                    unit: "s",
                    tone: "info",
                    values: buildSecs
                ),
                ProbeCardBlock(
                    type: .action,
                    action: ProbeCardAction(
                        kind: .refresh,
                        label: "Trigger probe sync",
                        icon: "arrow.triangle.2.circlepath",
                        tone: "accent",
                        confirm: true,
                        target: "github-actions"
                    )
                ),
            ]
        )

        return [quotaCard, fleetCard, ciCard]
    }
}
