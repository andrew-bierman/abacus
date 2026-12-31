//! Placeholder tab used until a domain tab lands. Honest about being a
//! placeholder: it renders its title and says the tab is not ported yet,
//! rather than faking data.

use tui_kit::{Sidebar, blank, line, seg};

use crate::TabView;

use crate::Tab;

pub struct PlaceholderTab {
    id: &'static str,
    title: &'static str,
}

impl PlaceholderTab {
    pub fn new(id: &'static str, title: &'static str) -> Self {
        PlaceholderTab { id, title }
    }
}

impl Tab for PlaceholderTab {
    fn id(&self) -> &'static str {
        self.id
    }

    fn title(&self) -> &'static str {
        self.title
    }

    fn render(&mut self, _w: u16, _h: u16) -> TabView {
        TabView {
            sidebar: Sidebar {
                header: vec![line(seg(self.title, tui_kit::TEXT))],
                body: vec![blank()],
                selected: 0,
                footer: Vec::new(),
            },
            detail: vec![
                line(seg(format!("{} is not ported yet.", self.title), tui_kit::MUTED)),
                blank(),
                line(seg("The shell, header and footer work; this tab lands next.", tui_kit::FAINT)),
            ],
            show_detail: false,
            scroll: 0,
        }
    }
}
