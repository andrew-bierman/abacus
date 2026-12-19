-- Headless tests for rex/lua/abacus with a stubbed `rex`. Run from the repo root:
--   luajit rex/test/abacus_test.lua      (or lua5.1)
-- Stubs cannot prove live Rex behaviour; that is checked by hand with `rex config check`.
package.path = "rex/lua/?.lua;rex/lua/?/init.lua;" .. package.path

local function slurp(path)
  local f = assert(io.open(path, "rb"))
  local s = f:read("*a")
  f:close()
  return s
end

-- A small JSON decoder for the fixtures (Rex provides rex.json.decode itself).
local function decode(s)
  local i = 1
  local function ws() i = s:find("%S", i) or #s + 1 end
  local value
  local function str()
    local out, j = {}, i + 1
    while true do
      local c = s:sub(j, j)
      if c == '"' then i = j + 1; return table.concat(out) end
      if c == "\\" then
        local n = s:sub(j + 1, j + 1)
        local map = { n = "\n", t = "\t", r = "\r", b = "\b", f = "\f" }
        if n == "u" then out[#out + 1] = "?"; j = j + 6 else out[#out + 1] = map[n] or n; j = j + 2 end
      else out[#out + 1] = c; j = j + 1 end
    end
  end
  function value()
    ws()
    local c = s:sub(i, i)
    if c == "{" then
      local t = {}
      i = i + 1; ws()
      if s:sub(i, i) == "}" then i = i + 1; return t end
      while true do
        ws(); local k = str(); ws(); i = i + 1 -- the colon
        t[k] = value(); ws()
        local d = s:sub(i, i); i = i + 1
        if d == "}" then return t end
      end
    elseif c == "[" then
      local t = {}
      i = i + 1; ws()
      if s:sub(i, i) == "]" then i = i + 1; return t end
      while true do
        t[#t + 1] = value(); ws()
        local d = s:sub(i, i); i = i + 1
        if d == "]" then return t end
      end
    elseif c == '"' then return str()
    elseif s:sub(i, i + 3) == "true" then i = i + 4; return true
    elseif s:sub(i, i + 4) == "false" then i = i + 5; return false
    elseif s:sub(i, i + 3) == "null" then i = i + 4; return nil
    else
      local num = s:match("^-?%d+%.?%d*[eE]?[+-]?%d*", i)
      i = i + #num
      return tonumber(num)
    end
  end
  local ok, v = pcall(value)
  if not ok then return nil, tostring(v) end
  return v
end

local ready_json = slurp("rex/test/fixtures/tasks-ready.json")
local status_json = slurp("rex/test/fixtures/status.json")

local failures, count = 0, 0
local function check(name, cond, detail)
  count = count + 1
  if not cond then
    failures = failures + 1
    print("FAIL " .. name .. (detail and (": " .. tostring(detail)) or ""))
  end
end

local function expect_error(name, fn, needle)
  local ok, err = pcall(fn)
  check(name, not ok and tostring(err):find(needle, 1, true), err)
end

-- A fresh stubbed Rex per scenario. `exec` is the function rex.exec calls.
local function stub(exec)
  local s = { actions = {}, execs = {}, windows = {}, picks = {}, focused = {} }
  _G.rex = {
    action = function(a) s.actions[a.name] = a end,
    exec = function(argv, o)
      s.execs[#s.execs + 1] = { argv = argv, opts = o }
      return exec(argv, o)
    end,
    json = { decode = decode },
    layout = { block = function(b) return b end },
    session = {
      new_window = function(a) s.windows[#s.windows + 1] = a; return { window_id = "w1" } end,
      view = function() return { windows = s.view or {} } end,
      list_blocks = function() return { blocks = s.blocks or {} } end,
      focus_block = function(a) s.focused[#s.focused + 1] = a.block_id; return {} end,
    },
    ui = {
      pick = function(a) s.picks[#s.picks + 1] = a; return s.choice end,
      input = function() return s.typed end,
    },
  }
  return s
end

local function by_argv(map)
  return function(argv)
    local r = map[table.concat(argv, " ")]
    if r == nil then return nil, "no such file" end
    return r
  end
end

local mod = require("abacus")
check("module has setup", type(mod.setup) == "function")

-- 1. setup registers actions, idempotently, running nothing.
local s = stub(function() error("setup must not run abacus") end)
mod.setup({}, nil)
mod.setup(nil, { name = "andrew-bierman/abacus" })
local names = {}
for n in pairs(s.actions) do names[#names + 1] = n end
table.sort(names)
check("six actions", table.concat(names, ",") == "abacus_cockpit,abacus_jump,abacus_layout,abacus_monitor,abacus_ready,abacus_status", table.concat(names, ","))
for n, a in pairs(s.actions) do
  check(n .. " title", type(a.title) == "string" and a.title ~= "")
  check(n .. " description", type(a.description) == "string" and a.description ~= "")
end
check("setup ran nothing", #s.execs == 0 and #s.windows == 0)

-- 2. option validation.
expect_error("unknown option", function() mod.setup({ colour = "x" }) end, "unknown option colour")
expect_error("limit range", function() mod.setup({ limit = 0 }) end, "opts.limit")
expect_error("limit whole", function() mod.setup({ limit = 1.5 }) end, "opts.limit")
expect_error("timeout range", function() mod.setup({ timeout = 26 }) end, "opts.timeout")
expect_error("abacus type", function() mod.setup({ abacus = 3 }) end, "opts.abacus")
expect_error("tracker type", function() mod.setup({ tracker = "" }) end, "opts.tracker")
expect_error("opts type", function() mod.setup("x") end, "opts must be a table")

-- 3. ready queue: argv, no shell, picker, window.
local ready_cmd = "abacus tasks list --preset ready --limit 50 --json"
s = stub(by_argv({ [ready_cmd] = { ok = true, code = 0, stdout = ready_json, stderr = "" } }))
mod.setup({})
s.choice = "ac-15"
local res = s.actions.abacus_ready.run({}, {})
check("ready argv", s.execs[1] and s.execs[1].argv[1] == "abacus" and #s.execs[1].argv == 8, s.execs[1] and table.concat(s.execs[1].argv, " "))
check("ready timeout passed", s.execs[1].opts.timeout == 20)
check("ready picker rows", #s.picks[1].items == 3, #s.picks[1].items)
check("ready picker title", s.picks[1].title == "3 ready of 14 tasks", s.picks[1].title)
check("ready first row", s.picks[1].items[1].title == "ac-01  Fleet workspace")
check("ready opens tasks tab", s.windows[1] and s.windows[1].window_label == "Abacus · ac-15"
  and table.concat(s.windows[1].layout.options.command, " ") == "abacus tui --tab tasks")
check("ready result", res.item == "ac-15" and res.window_id == "w1")

-- cancelled picker opens nothing
s = stub(by_argv({ [ready_cmd] = { ok = true, code = 0, stdout = ready_json } }))
mod.setup({})
s.choice = nil
s.actions.abacus_ready.run({}, {})
check("cancelled opens nothing", #s.windows == 0)

-- tracker, limit and a path with spaces and shell characters stay single argv words
local nasty = "/tmp/a b; rm -rf $HOME"
s = stub(function(argv) return { ok = true, code = 0, stdout = '{"rows":[],"ready":0}' } end)
mod.setup({ abacus = "/opt/ab acus/abacus", tracker = nasty, limit = 5 })
local empty = s.actions.abacus_ready.run({}, {})
local a = s.execs[1].argv
check("custom abacus path is argv[1]", a[1] == "/opt/ab acus/abacus")
check("tracker is one argv word", a[#a - 1] == "--tracker" and a[#a] == nasty and a[7] == "5")
check("empty queue says so", empty.ready == 0 and #s.picks == 0)

-- hostile row ids are dropped, titles lose control characters
local hostile = '{"rows":[{"id":"x; rm -rf","title":"bad"},{"id":"ok-1","title":"a\\u001b[31mb\\nc","priority":2}],"ready":2,"total":9}'
s = stub(function() return { ok = true, code = 0, stdout = hostile } end)
mod.setup({})
s.actions.abacus_ready.run({}, {})
check("hostile id dropped", #s.picks[1].items == 1 and s.picks[1].items[1].id == "ok-1")
check("no control chars", not s.picks[1].items[1].title:find("%c"))

-- 4. failures are plain words.
s = stub(function() return nil, "executable file not found" end)
mod.setup({})
expect_error("missing abacus", function() s.actions.abacus_ready.run({}, {}) end, "brew install andrew-bierman/tap/abacus")
s = stub(function() return { ok = false, timed_out = true, code = -1, stdout = "" } end)
mod.setup({ timeout = 3 })
expect_error("timeout", function() s.actions.abacus_status.run({}, {}) end, "more than 3 seconds")
s = stub(function() return { ok = false, code = 2, stdout = "", stderr = "usage: abacus\nmore" } end)
mod.setup({})
expect_error("usage error", function() s.actions.abacus_ready.run({}, {}) end, "exited 2: usage: abacus")

-- 5. status: exit 1 with a valid report is still shown.
s = stub(function() return { ok = false, code = 1, stdout = status_json } end)
mod.setup({})
local st = s.actions.abacus_status.run({}, {})
check("status argv", s.execs[1].argv[2] == "status" and s.execs[1].argv[3] == "--json")
check("status rows", st.modules == #s.picks[1].items and st.modules >= 3, st.modules)
check("status summary shown", s.picks[1].items[1].subtitle ~= "")

-- 6. cockpit, layout, jump.
s = stub(function() error("not used") end)
mod.setup({ abacus = "ab" })
s.actions.abacus_cockpit.run({}, { tab = "Leases" })
check("cockpit tab", table.concat(s.windows[1].layout.options.command, " ") == "ab tui --tab leases" and s.windows[1].window_label == "Abacus · Leases")
expect_error("cockpit bad tab", function() s.actions.abacus_cockpit.run({}, { tab = "x; y" }) end, "tab must be one of")
s.view = { { label = "board" }, { label = "Tasks" } }
local lay = s.actions.abacus_layout.run({}, {})
check("layout skips open tabs", lay.opened == 3 and #s.windows == 4, lay.opened)

s.blocks = { { block_id = "b1", label = "bd-1" }, { block_id = "b2", label = "bd-12" } }
s.actions.abacus_jump.run({}, { item = "bd-1" })
check("jump matches whole id", s.focused[1] == "b1" and #s.focused == 1)
expect_error("jump rejects shell text", function() s.actions.abacus_jump.run({}, { item = "bd-1; ls" }) end, "not an item id")
expect_error("jump unknown", function() s.actions.abacus_jump.run({}, { item = "zz-9" }) end, "no terminal is labelled")
s.blocks = { { block_id = "b1", label = "bd-1" }, { block_id = "b3", label = "fm-bd-1" } }
expect_error("jump ambiguous", function() s.actions.abacus_jump.run({}, { item = "bd-1" }) end, "2 terminals")

print(string.format("%d checks, %d failed", count, failures))
os.exit(failures == 0 and 0 or 1)
