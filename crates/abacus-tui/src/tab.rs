//! The tab contract: one domain per tab, rendered by the cockpit shell.
//!
//! A tab owns its own state and knows nothing about the header, the footer
//! or the other tabs. It returns a [`TabView`] — a sidebar and a detail
//! pane — and the [`crate::cockpit::Cockpit`] composes it with the header,
//! footer and help overlay. Domain logic lives in `abacus-core`; a tab only
//! renders the typed reports it is given.

use tui_kit::ratatui::crossterm::event::KeyEvent;
use tui_kit::{Binding, Flow, Row, Sidebar};

/// One frame of a tab: the sidebar list and the detail pane beside it.
#[derive(Default)]
pub struct TabView {
    pub sidebar: Sidebar,
    pub detail: Vec<Row>,
    /// Which pane a narrow terminal shows (see `tui_kit::is_narrow`).
    pub show_detail: bool,
    /// Detail rows scrolled off the top.
    pub scroll: usize,
}

/// One domain tab in the cockpit.
pub trait Tab {
    /// Stable id used by `--tab NAME` and the `1`-`6` keys: `board`, `tasks`, …
    fn id(&self) -> &'static str;
    /// Title shown in the header, e.g. `Board`.
    fn title(&self) -> &'static str;
    /// Render one frame at terminal size `w` x `h` (header and footer are
    /// drawn by the cockpit, so `h` is the full terminal height).
    fn render(&mut self, w: u16, h: u16) -> TabView;
    /// Handle a key the cockpit did not claim globally. Return
    /// [`Flow::Exit`] to quit the whole app.
    fn key(&mut self, key: KeyEvent) -> Flow {
        let _ = key;
        Flow::Continue
    }
    /// Called about every 80 ms by the event loop.
    fn tick(&mut self) -> Flow {
        Flow::Continue
    }
    /// Key bindings for the footer and the `?` help, in display order.
    /// Use `Binding<()>`; the cockpit only reads `keys`, `show`, `short`
    /// and `help`.
    fn bindings(&self) -> Vec<Binding<()>> {
        Vec::new()
    }
    /// Text pinned to the right of the header for this tab, e.g. counts.
    fn header_right(&self) -> Vec<tui_kit::ratatui::text::Span<'static>> {
        Vec::new()
    }
}
