//! The tab contract: one domain per tab, rendered by the cockpit shell.
//!
//! A tab owns its state and knows nothing about the header, the footer or the
//! other tabs. On wide terminals the tab draws its own panes; on narrow ones
//! it decides what fits. Domain logic lives in `abacus-core`; a tab only
//! renders the typed reports it is given.

use tui_kit::ratatui::Frame;
use tui_kit::ratatui::crossterm::event::KeyEvent;
use tui_kit::ratatui::layout::Rect;
use tui_kit::{Binding, Flow, Row, Sidebar};

/// Legacy sidebar/detail frame kept while tabs migrate to direct drawing.
#[derive(Default)]
pub struct TabView {
    pub sidebar: Sidebar,
    pub detail: Vec<Row>,
    pub show_detail: bool,
    pub scroll: usize,
}

/// One domain tab in the cockpit.
pub trait Tab {
    /// Stable id used by `--tab NAME` and the `1`-`6` keys: `board`, `tasks`, …
    fn id(&self) -> &'static str;
    /// Title shown in the header, e.g. `Board`.
    fn title(&self) -> &'static str;
    /// Whether this tab draws itself with the ratatui widgets in `draw`.
    fn direct(&self) -> bool {
        false
    }
    /// Draw the tab body into `area` (inside the header rule and above footer).
    fn draw(&mut self, _frame: &mut Frame, _area: Rect) {}
    /// Legacy render path; migrated tabs return the default.
    fn render(&mut self, _w: u16, _h: u16) -> TabView {
        TabView::default()
    }
    /// Handle a key the cockpit did not claim globally.
    fn key(&mut self, key: KeyEvent) -> Flow {
        let _ = key;
        Flow::Continue
    }
    /// Called about every 80 ms by the event loop.
    fn tick(&mut self) -> Flow {
        Flow::Continue
    }
    /// Key bindings for the footer and the `?` help, in display order.
    fn bindings(&self) -> Vec<Binding<()>> {
        Vec::new()
    }
    /// Key bindings enabled for a terminal of `width` columns (the footer's view).
    fn bindings_for(&self, width: usize) -> Vec<Binding<()>> {
        let _ = width;
        self.bindings()
    }
    /// Text pinned to the right of the header for this tab, e.g. counts.
    fn header_right(&self) -> Vec<tui_kit::ratatui::text::Span<'static>> {
        Vec::new()
    }
}
