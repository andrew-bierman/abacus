-- Abacus for Rex, installed with Amber. Optional: Rex loads this only when your init.lua lists it
-- (see the README, "Optional: Rex"). Plugin code runs inside the Rex server and is not sandboxed.
--
-- setup() only registers actions: it runs abacus never, opens no network connection and writes no file.
-- Every command is an argv array given to rex.exec (no shell). The plugin reads `abacus ... --json`
-- and opens windows or focuses a pane; it types into nothing and closes nothing.
local M = {}

local SHELL = "com.superlogical.terminal.shell"
-- The cockpit tabs, in order: the window label and the `abacus tui --tab` value (as `abacus rex layout`).
local TABS = {
  { "Board", "board" }, { "Tasks", "tasks" }, { "Leases", "leases" },
  { "Queues", "queues" }, { "Agents", "agents" },
}
local INSTALL = "abacus is not installed or not on the Rex host's PATH. "
  .. "Install it with: brew install andrew-bierman/tap/abacus (more in https://github.com/andrew-bierman/abacus#install), "
  .. "or set opts.abacus to its full path."

local function fail(why) error("abacus: " .. why, 0) end

-- Options, all optional. An unknown key is an error so a typo does not silently do nothing.
local DEFAULTS = { abacus = "abacus", tracker = false, limit = 50, timeout = 20 }

local function resolve(opts)
  if opts == nil then opts = {} end
  if type(opts) ~= "table" then fail("opts must be a table") end
  local cfg = {}
  for k, v in pairs(DEFAULTS) do cfg[k] = v end
  for k, v in pairs(opts) do
    if DEFAULTS[k] == nil then fail("unknown option " .. tostring(k) .. " (known: abacus, tracker, limit, timeout)") end
    cfg[k] = v
  end
  if type(cfg.abacus) ~= "string" or cfg.abacus == "" or cfg.abacus:find("%z") then fail("opts.abacus must be a command or path") end
  if cfg.tracker ~= false and (type(cfg.tracker) ~= "string" or cfg.tracker == "" or cfg.tracker:find("%z")) then
    fail("opts.tracker must be a folder path")
  end
  if type(cfg.limit) ~= "number" or cfg.limit % 1 ~= 0 or cfg.limit < 1 or cfg.limit > 200 then fail("opts.limit must be a whole number from 1 to 200") end
  if type(cfg.timeout) ~= "number" or cfg.timeout < 1 or cfg.timeout > 25 then fail("opts.timeout must be from 1 to 25 seconds (a Rex action has 30)") end
  return cfg
end

-- Run `abacus ARGS --json` and return the decoded report. A non-zero exit is fine when the report
-- parses (status exits 1 while a tool is not ready); otherwise say why plainly.
local function report(cfg, args)
  local argv = { cfg.abacus }
  for _, a in ipairs(args) do argv[#argv + 1] = a end
  local r = rex.exec(argv, { timeout = cfg.timeout })
  if r == nil then fail(INSTALL) end
  if r.timed_out then fail("`abacus " .. args[1] .. "` took more than " .. cfg.timeout .. " seconds") end
  local data = rex.json.decode(r.stdout or "")
  if type(data) ~= "table" then
    local why = tostring(r.stderr or ""):match("[^\r\n]+") or "no report"
    fail("`abacus " .. args[1] .. "` exited " .. tostring(r.code) .. ": " .. why)
  end
  return data
end

local function text(v, fallback)
  if type(v) ~= "string" then return fallback or "" end
  return (v:gsub("%c", " "))
end

local function block(argv)
  return rex.layout.block{ flavor = SHELL, options = { command = argv, interactive = true } }
end

local function open_window(cfg, label, extra, focus)
  local argv = { cfg.abacus }
  for _, a in ipairs(extra) do argv[#argv + 1] = a end
  local w, err = rex.session.new_window{ window_label = label, layout = block(argv), focus = focus }
  if err ~= nil then fail(err) end
  return w
end

local function windows()
  local view = rex.session.view{}
  return (view and view.windows) or {}
end

-- Does a pane or window label name the item? The id itself, or the labels other Rex plugins give
-- (`wt.<id>.agent`, `fm-<id>`). Whole and case-insensitive, so `bd-1` never matches `bd-12`.
local function names(label, item)
  local l, want = string.lower(label or ""), string.lower(item)
  return l == want or l == "wt." .. want .. ".agent" or l == "fm-" .. want
end

local function valid_id(item)
  return type(item) == "string" and #item >= 2 and #item <= 64 and item:match("^[%w][%w._-]*$") ~= nil
end

function M.setup(opts, _ctx)
  local cfg = resolve(opts)

  rex.action{
    name = "abacus_cockpit",
    title = "Abacus: Open Cockpit",
    description = "Open a window with the abacus cockpit: Board, Tasks, Leases, Queues, Agents",
    keywords = "abacus cockpit board tasks leases queues agents",
    category = "Abacus",
    args = { tab = "string?" },
    run = function(_, args)
      args = args or {}
      local extra, label = { "tui" }, "Abacus"
      if args.tab ~= nil and args.tab ~= "" then
        local found
        for _, t in ipairs(TABS) do
          if string.lower(args.tab) == t[2] then found = t end
        end
        if found == nil then fail("tab must be one of board, tasks, leases, queues, agents") end
        extra, label = { "tui", "--tab", found[2] }, "Abacus · " .. found[1]
      end
      return { window_id = open_window(cfg, label, extra, true).window_id }
    end,
  }

  rex.action{
    name = "abacus_layout",
    title = "Abacus: Open Cockpit Tabs",
    description = "Open Board, Tasks, Leases, Queues and Agents as tabs, skipping the ones already open",
    keywords = "abacus layout tabs cockpit",
    category = "Abacus",
    run = function()
      local open, opened = {}, 0
      for _, w in ipairs(windows()) do open[string.lower(w.label or "")] = true end
      for _, t in ipairs(TABS) do
        if not open[string.lower(t[1])] then
          open_window(cfg, t[1], { "tui", "--tab", t[2] }, opened == 0)
          opened = opened + 1
        end
      end
      return { opened = opened }
    end,
  }

  rex.action{
    name = "abacus_monitor",
    title = "Abacus: Open Agent Monitor",
    description = "Open a window with the full-screen monitor of running coding agents",
    keywords = "abacus monitor agents",
    category = "Abacus",
    run = function()
      return { window_id = open_window(cfg, "Abacus · Monitor", { "monitor" }, true).window_id }
    end,
  }

  rex.action{
    name = "abacus_jump",
    title = "Abacus: Jump to Item Terminal…",
    description = "Focus the pane or tab labelled with an item id such as bd-7",
    keywords = "abacus jump focus terminal item task run",
    category = "Abacus",
    args = { item = "string?" },
    run = function(_, args)
      local item = (args or {}).item
      if (item == nil or item == "") and rex.ui and rex.ui.input then
        item = rex.ui.input{ title = "Jump to item", placeholder = "item id, such as bd-7" }
      end
      if item == nil or item == "" then return end
      if not valid_id(item) then fail("not an item id: " .. tostring(item)) end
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

  rex.action{
    name = "abacus_ready",
    title = "Abacus: Ready Tasks…",
    description = "List the tasks that are ready to start (abacus tasks list --preset ready) and open the Tasks tab for the one you pick",
    keywords = "abacus ready tasks queue next",
    category = "Abacus",
    run = function()
      local args = { "tasks", "list", "--preset", "ready", "--limit", tostring(cfg.limit), "--json" }
      if cfg.tracker then
        args[#args + 1] = "--tracker"
        args[#args + 1] = cfg.tracker
      end
      local data = report(cfg, args)
      local items = {}
      for _, row in ipairs(type(data.rows) == "table" and data.rows or {}) do
        if type(row) == "table" and valid_id(row.id) then
          local who = type(row.assignee) == "string" and row.assignee ~= "" and (" · " .. text(row.assignee)) or ""
          items[#items + 1] = {
            id = row.id,
            title = row.id .. "  " .. text(row.title, "(untitled)"),
            subtitle = "P" .. tostring(tonumber(row.priority) or "?") .. " " .. text(row.type) .. who,
            detail = text(row.age),
          }
        end
      end
      if #items == 0 then return { ready = 0, message = "no tasks are ready" } end
      local total = tonumber(data.total)
      local id = rex.ui.pick{
        title = tostring(tonumber(data.ready) or #items) .. " ready" .. (total and (" of " .. total .. " tasks") or ""),
        items = items,
      }
      if id == nil then return { ready = #items } end
      if not valid_id(id) then fail("not an item id: " .. tostring(id)) end
      local w = open_window(cfg, "Abacus · " .. id, { "tui", "--tab", "tasks" }, true)
      return { ready = #items, item = id, window_id = w.window_id }
    end,
  }

  rex.action{
    name = "abacus_status",
    title = "Abacus: Status",
    description = "Show what abacus status reports for each tool (read only)",
    keywords = "abacus status health doctor leases queues agents",
    category = "Abacus",
    run = function()
      local data = report(cfg, { "status", "--json" })
      local items = {}
      for _, m in ipairs(type(data.modules) == "table" and data.modules or {}) do
        if type(m) == "table" and type(m.id) == "string" then
          local detection = type(m.detection) == "table" and m.detection or {}
          local status = type(m.status) == "table" and m.status or {}
          items[#items + 1] = {
            id = m.id,
            title = text(m.name, m.id),
            subtitle = text(status.summary),
            detail = text(detection.state),
          }
        end
      end
      if #items == 0 then return { modules = 0, message = "abacus reported no tools" } end
      rex.ui.pick{ title = "Abacus status", items = items }
      return { modules = #items }
    end,
  }

  return cfg
end

return M
