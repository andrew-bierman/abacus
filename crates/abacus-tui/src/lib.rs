//! The ratatui cockpit, built on tui-kit.
//!
//! The shell ([`cockpit::Cockpit`]) draws the header, footer and help and
//! delegates to one [`Tab`] per domain. Tabs render typed `abacus-core`
//! reports; the shell holds no domain logic.

pub mod board;
pub mod cockpit;
pub mod placeholder;
pub mod render;
pub mod tab;

pub use cockpit::{TAB_IDS, Cockpit, tab_index};
pub use placeholder::PlaceholderTab;
pub use tab::{Tab, TabView};
