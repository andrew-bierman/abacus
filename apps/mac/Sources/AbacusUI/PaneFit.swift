import CoreGraphics

/// Which side panes a window has room for. `inspectorShown` is what the user chose in a wide window and is what gets
/// restored; a narrow window keeps its own, closed to begin with, so shrinking and widening never loses the choice.
extension AppModel {
    func windowWidthChanged(_ width: CGFloat) {
        // A window is never narrower than the minimum, so anything less is a layout pass still under way.
        guard width >= Layout.windowMinWidth - 1 else { return }
        let narrow = width < Layout.twoPaneMinWidth
        guard narrow != narrowWindow else { return }
        narrowWindow = narrow
        narrowInspector = false
    }

    /// Whether the tasks screen's detail panel is open.
    var taskInspectorOpen: Bool {
        get { narrowWindow ? narrowInspector : inspectorShown }
        set {
            if narrowWindow { narrowInspector = newValue } else { inspectorShown = newValue }
        }
    }
}
