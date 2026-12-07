-- Abacus actions for Rex: open the cockpit, open its tabs, or jump to the terminal of an item.
--
-- Optional. Rex loads this file only when your init.lua says so; abacus never edits init.lua.
-- Nothing here types into a terminal, closes, moves or renames anything: it opens windows that
-- run `abacus tui` and focuses an existing pane.

-- The command the windows run. Put a full path here if abacus is not on the PATH of the Rex host.
local abacus = "abacus"

local shell = "com.superlogical.terminal.shell"
-- The cockpit tabs, in order: the window label and the `abacus tui --tab` value (the same as `abacus rex layout`).
local tabs = {
  { "Board", "board" }, { "Tasks", "tasks" }, { "Leases", "leases" },
  { "Queues", "queues" }, { "Agents", "agents" },
}

local function fail(why) error("abacus: " .. why, 0) end

local function block(argv)
  return rex.layout.block{ flavor = shell, options = { command = argv, interactive = true } }
end

-- Open one window; a failed call is reported as the action's error.
local function open_window(label, argv, focus)
  local w, err = rex.session.new_window{ window_label = label, layout = block(argv), focus = focus }
  if err ~= nil then fail(err) end
  return w
end

-- The windows of this session, as { label, focused_block_id } rows (empty when they cannot be read).
local function windows()
  local view = rex.session.view{}
  return (view and view.windows) or {}
end

local function labels()
  local set = {}
  for _, w in ipairs(windows()) do set[string.lower(w.label or "")] = true end
  return set
end

-- abacus_cockpit: one window with the whole cockpit (it has its own tabs).
rex.action{
  name = "abacus_cockpit",
  title = "Abacus: Open Cockpit",
  description = "Open a window with the abacus cockpit: Board, Tasks, Leases, Queues, Agents",
  keywords = "abacus cockpit board tasks leases queues agents",
  args = { tab = "string?" },
  run = function(_, args)
    local argv = { abacus, "tui" }
    local label = "Abacus"
    if args.tab ~= nil and args.tab ~= "" then
      local found
      for _, t in ipairs(tabs) do
        if string.lower(args.tab) == t[2] then found = t end
      end
      if found == nil then fail("tab must be one of board, tasks, leases, queues, agents") end
      argv = { abacus, "tui", "--tab", found[2] }
      label = "Abacus · " .. found[1]
    end
    local w = open_window(label, argv, true)
    return { window_id = w.window_id }
  end,
}

-- abacus_layout: one window per cockpit tab; a tab that is already open is left alone.
rex.action{
  name = "abacus_layout",
  title = "Abacus: Open Cockpit Tabs",
  description = "Open Board, Tasks, Leases, Queues and Agents as tabs, skipping the ones already open",
  keywords = "abacus layout tabs cockpit",
  run = function()
    local open, opened = labels(), {}
    for _, t in ipairs(tabs) do
      if not open[string.lower(t[1])] then
        open_window(t[1], { abacus, "tui", "--tab", t[2] }, #opened == 0)
        opened[#opened + 1] = t[1]
      end
    end
    return { opened = #opened }
  end,
}

rex.action{
  name = "abacus_monitor",
  title = "Abacus: Open Agent Monitor",
  description = "Open a window with the full-screen monitor of running coding agents",
  keywords = "abacus monitor agents",
  run = function()
    local w = open_window("Abacus · Monitor", { abacus, "monitor" }, true)
    return { window_id = w.window_id }
  end,
}

-- Does a pane or window label name the item? The id itself, or the labels other Rex tools give:
-- `wt.<id>.agent` (rex-worktree-ops) and `fm-<id>` (firstmate). Compared whole and case-insensitively,
-- so `bd-1` never matches `bd-12`.
local function names(label, item)
  local l, want = string.lower(label or ""), string.lower(item)
  return l == want or l == "wt." .. want .. ".agent" or l == "fm-" .. want
end

-- abacus_jump: focus the terminal that carries an item id (a task, lease or run) as its label,
-- or its window's focused pane. More than one match is not guessed: the first is not picked.
rex.action{
  name = "abacus_jump",
  title = "Abacus: Jump to Item Terminal…",
  description = "Focus the pane or tab labelled with an item id such as bd-7",
  keywords = "abacus jump focus terminal item task run",
  args = { item = "string?" },
  run = function(_, args)
    local item = args.item
    if (item == nil or item == "") and rex.ui and rex.ui.input then
      item = rex.ui.input{ title = "Jump to item", placeholder = "item id, such as bd-7" }
    end
    if item == nil or item == "" then return end
    if #item < 2 or #item > 64 or not string.match(item, "^[%w][%w._-]*$") then fail("not an item id: " .. tostring(item)) end
    local found = {}
    local list = rex.session.list_blocks{}
    for _, b in ipairs((list and list.blocks) or {}) do
      if b.block_id and names(b.label, item) then found[#found + 1] = b.block_id end
    end
    if #found == 0 then -- no pane is named for it: a window may be
      for _, w in ipairs(windows()) do
        if w.focused_block_id and names(w.label, item) then found[#found + 1] = w.focused_block_id end
      end
    end
    if #found == 0 then fail("no terminal is labelled " .. item) end
    if #found > 1 then fail(#found .. " terminals are labelled " .. item .. "; pick one yourself") end
    local _, err = rex.session.focus_block{ block_id = found[1] }
    if err ~= nil then fail(err) end
    return { block_id = found[1] }
  end,
}
