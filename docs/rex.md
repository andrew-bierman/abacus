# Rex integration

If you use Rex, Abacus can lay out the cockpit there: `abacus rex layout` opens Board, Tasks, Leases, Queues and Agents as tabs (skipping ones already open). Inside a Rex terminal, the cockpit and `abacus monitor` also report their state to the tab header (blocked, working or idle); `ABACUS_REX_STATUS=0` turns that off. Checked against Rex 0.1.0-preview.25 and 1.0.1: a blocked tab shows the reason in place of its title with a dot, a working tab shows a three-dot mark.

The plugin in [integrations/rex](../integrations/rex/abacus.lua) adds four actions to Rex's command palette and `rex do`: `abacus_cockpit`, `abacus_layout`, `abacus_monitor` and `abacus_jump item=bd-7` (focus the pane or tab labelled with an item id; two matches are refused, not guessed). It only opens windows and focuses a pane; it types into nothing, and Abacus never edits your `init.lua`. To install it, copy the file and add one line to `init.lua` yourself:

```sh
cp integrations/rex/abacus.lua ~/.config/rex/abacus.lua
```

```lua
dofile(os.getenv("HOME") .. "/.config/rex/abacus.lua")
```

Then `rex config check` and `rex config reload`. If `abacus` is not on the Rex host's PATH, set the `abacus` variable at the top of the file to its full path.

## With Amber (optional)

The same actions, plus `abacus_ready` (pick one of your ready tasks; opens the Tasks tab) and `abacus_status` (one line per tool), install with [Amber](https://github.com/rawnly/amber), a third-party Rex plugin manager. Nothing in Abacus depends on it and the plugin is off until you add it. Add this to `~/.config/rex/init.lua` (every option is optional; this is the whole list):

```lua
amber.setup({
  plugins = {
    {
      "andrew-bierman/abacus",
      version = "^0.22.0",             -- optional: pin to an Abacus release tag
      opts = {
        abacus = "abacus",             -- command or full path, if it is not on the Rex host's PATH
        tracker = "/path/to/project",  -- --tracker DIR for the ready list; default: every workspace
        limit = 50,                    -- most rows in the ready list (1 to 200)
        timeout = 20,                  -- seconds before a call to abacus is stopped (1 to 25; a Rex action gets 30)
      },
    },
  },
})
```

```sh
rex config reload
amber install andrew-bierman/abacus
rex config check
```

The module is `rex/lua/abacus` in this repository, so no `main` is needed. The plugin runs `abacus ... --json` with an argument list (no shell), uses no network and writes nothing; if `abacus` is missing it says how to install it and never installs it. It needs Rex API revision 18 or later (Amber's own requirement; checked with Rex 1.0.1) and an Abacus with `tasks list --preset ready --json` (0.22 or later). Rex has no status-line API, so there is no widget; the tab header states above come from the cockpit itself. Plugins run with the Rex server's privileges and Amber does not sandbox them; the code is short and is in this repository.
