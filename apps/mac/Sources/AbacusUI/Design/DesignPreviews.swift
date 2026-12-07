#if DEBUG
import AbacusKit
import SwiftUI

// Every component in every state, light and dark (the Xcode canvas shows both with the scheme toggle).

#Preview("EmptyState and LoadingState") {
    HStack {
        EmptyState("No leases", symbol: "key", detail: "Nothing is held right now.")
        LoadingState("Checking your setup")
    }
    .frame(width: 560, height: 220)
}

#Preview("Panels") {
    VStack(spacing: Space.md) {
        Text("A neutral notice").panel()
        Text("Danger: runs a program").panel(.danger)
        Text(verbatim: "abacus close ac-12").font(.codeBlock).panel(.code)
        Text("A card").panel(.card).cardOutline(selected: true)
        Text("A column").panel(.column, highlighted: true)
    }
    .padding(Space.lg).frame(width: 360)
}

#Preview("KeyValueRow and RowContainer") {
    Form {
        KeyValueRow("Harness", "claude")
        KeyValueRow("ID", "ac-12", mono: true)
        RowContainer {
            Text("A task title").font(.rowTitle)
            Text("ac-12  P1").rowDetail()
        }
    }
    .formStyle(.grouped).frame(width: 360, height: 200)
}

#Preview("SectionHeader") {
    VStack(alignment: .leading, spacing: Space.md) {
        SectionHeader("Channels")
        SectionHeader("Runs") { Text("3 running") }
    }
    .padding(Space.lg).frame(width: 320)
}

#Preview("StatusBadge and Pill") {
    VStack(alignment: .leading, spacing: Space.sm) {
        StatusBadge("Open", symbol: "circle")
        StatusBadge("Blocked", symbol: "nosign", tone: .danger)
        StatusBadge("Done", symbol: "checkmark.circle.fill", tone: .success)
        Pill("out of date", tone: .warning)
    }
    .padding(Space.lg)
}
#endif
