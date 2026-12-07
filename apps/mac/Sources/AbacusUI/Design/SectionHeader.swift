import SwiftUI

/// The title of a block inside a screen that is not a `Form` or `List` section (those have their own headers).
/// Always a heading for VoiceOver.
public struct SectionHeader<Accessory: View>: View {
    let title: Text
    let accessory: Accessory

    public init(_ title: LocalizedStringKey, @ViewBuilder accessory: () -> Accessory) {
        self.title = Text(title)
        self.accessory = accessory()
    }

    public init(verbatim title: String, @ViewBuilder accessory: () -> Accessory) {
        self.title = Text(verbatim: title)
        self.accessory = accessory()
    }

    public var body: some View {
        HStack(spacing: Space.sm) {
            title.font(.sectionTitle).accessibilityAddTraits(.isHeader)
            Spacer(minLength: Space.sm)
            accessory.foregroundStyle(.secondary)
        }
    }
}

public extension SectionHeader where Accessory == EmptyView {
    init(_ title: LocalizedStringKey) { self.init(title) { EmptyView() } }
    init(verbatim title: String) { self.init(verbatim: title) { EmptyView() } }
}
