import Foundation
import SwiftUI
#if canImport(AppKit)
import AppKit
#elseif canImport(UIKit)
import UIKit
#endif

/// Cross-platform clipboard abstraction for macOS (`AppKit`) and iOS/iPadOS (`UIKit`).
public enum PlatformClipboard {
    /// Writes plain text to the system pasteboard.
    public static func copy(_ text: String) {
        #if canImport(AppKit)
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        #elseif canImport(UIKit)
        UIPasteboard.general.string = text
        #endif
    }

    /// Reads the current plain-text string from the system pasteboard, if available.
    public static func currentString() -> String? {
        #if canImport(AppKit)
        NSPasteboard.general.string(forType: .string)
        #elseif canImport(UIKit)
        UIPasteboard.general.string
        #else
        nil
        #endif
    }
}

/// Cross-platform tactile feedback (UIKit haptics on iOS/iPadOS, zero-overhead no-op on macOS).
@MainActor
public enum PlatformHaptics {
    public static func selection() {
        #if os(iOS)
        UISelectionFeedbackGenerator().selectionChanged()
        #endif
    }

    public static func impact() {
        #if os(iOS)
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        #endif
    }

    public static func success() {
        #if os(iOS)
        UINotificationFeedbackGenerator().notificationOccurred(.success)
        #endif
    }

    public static func warning() {
        #if os(iOS)
        UINotificationFeedbackGenerator().notificationOccurred(.warning)
        #endif
    }
}

/// Compile-time capability flags shared by cross-platform SwiftUI views.
public enum PlatformCapabilities {
    /// True only on unsandboxed macOS desktop builds that can spawn the local `abacus` helper.
    public static var supportsSubprocesses: Bool {
        #if os(macOS) && !APP_STORE
        true
        #else
        false
        #endif
    }

    /// True when the host platform supports launching a replacement app instance and terminating self.
    public static var supportsAppRelaunch: Bool {
        #if canImport(AppKit)
        true
        #else
        false
        #endif
    }

    /// True on macOS desktop builds; false on iOS/iPadOS/watchOS/tvOS targets.
    public static var isDesktop: Bool {
        #if os(macOS)
        true
        #else
        false
        #endif
    }

    /// Human-readable OS label used in diagnostic reports.
    public static var osName: String {
        #if os(macOS)
        "macOS"
        #elseif os(iOS)
        "iOS"
        #elseif os(visionOS)
        "visionOS"
        #elseif os(watchOS)
        "watchOS"
        #elseif os(tvOS)
        "tvOS"
        #else
        "Apple"
        #endif
    }
}

extension View {
    /// Applies `.link` button styling on macOS and `.borderless` on iOS/iPadOS where `.link` is unavailable.
    @ViewBuilder
    func linkButtonStyle() -> some View {
        #if os(macOS)
        buttonStyle(.link)
        #else
        buttonStyle(.borderless)
        #endif
    }

    /// Sets the navigation subtitle where supported (macOS 15+ and iOS 26+).
    @ViewBuilder
    func platformNavigationSubtitle(_ subtitle: String) -> some View {
        #if os(macOS)
        navigationSubtitle(subtitle)
        #elseif compiler(>=6.2)
        // The iOS 18 SDK marks the modifier unavailable, so `#available` alone does not compile there.
        if #available(iOS 26, *) {
            navigationSubtitle(subtitle)
        } else {
            self
        }
        #else
        self
        #endif
    }

    /// Disables alternating table row backgrounds on macOS (no-op on iOS/iPadOS where the modifier is unavailable).
    @ViewBuilder
    func platformNoAlternatingRowBackgrounds() -> some View {
        #if os(macOS)
        alternatingRowBackgrounds(.disabled)
        #else
        self
        #endif
    }
}
