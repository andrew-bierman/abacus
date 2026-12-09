package agents

import (
	"bytes"
	"testing"
)

// splitTranscript deterministically splits fuzz input into a header line and
// line slices so both head-only and line-slice parser paths are exercised.
func splitTranscript(data []byte) (head []byte, lines [][]byte) {
	if len(data) == 0 {
		return nil, nil
	}
	lines = bytes.Split(data, []byte("\n"))
	return lines[0], lines
}

var commonTranscriptSeeds = [][]byte{
	nil,
	{},
	[]byte("\n"),
	[]byte("{"),
	[]byte(`{"type":`),
	[]byte(`{"type":123,"timestamp":true,"role":[]}`),
	[]byte(`{"type":"user","timestamp":"not-a-time","message":{"role":123,"content":null}}`),
}

func addCommonTranscriptSeeds(f *testing.F, extra ...[]byte) {
	f.Helper()
	for _, seed := range commonTranscriptSeeds {
		f.Add(seed)
	}
	for _, seed := range extra {
		f.Add(seed)
	}
}

func FuzzParseClaude(f *testing.F) {
	addCommonTranscriptSeeds(f,
		[]byte(`{"type":"user","sessionId":"sess-claude-2","cwd":"/work/cellar","message":{"role":"user","content":[{"type":"text","text":"Rename the barrel type"}]}}`+"\n"+
			`{"type":"user","sessionId":"sess-claude-2","cwd":"/work/cellar","isMeta":true,"message":{"role":"user","content":"<command-name>/clear</command-name>"}}`+"\n"+
			`{"type":"assistant","sessionId":"sess-claude-2","cwd":"/work/cellar","message":{"role":"assistant","model":"claude-demo-1","content":[{"type":"text","text":"Done."}]}}`),
		[]byte(`{"type":"user","sessionId":"sess-claude-1","cwd":"/work/orchard","gitBranch":"feat/pears","isSidechain":false,"message":{"role":"user","content":"Add a pear counter"}}`+"\n"+
			`{"type":"assistant","sessionId":"sess-claude-1","cwd":"/work/orchard","message":{"role":"assistant","model":"claude-demo-1","content":[{"type":"text","text":"On it."},{"type":"tool_use","id":"t1","name":"Edit","input":{"file_path":"/work/orchard/report.go"}}],"usage":{"input_tokens":10,"output_tokens":5}}}`),
		[]byte(`{"type":"assistant","isApiErrorMessage":true,"message":{"id":"m1","model":"<synthetic>","content":[{"type":"tool_result"}]}}`),
	)
	f.Fuzz(func(t *testing.T, data []byte) {
		_, lines := splitTranscript(data)
		_ = parseClaude(lines)
	})
}

func FuzzParseCodex(f *testing.F) {
	addCommonTranscriptSeeds(f,
		[]byte(`{"timestamp":"2026-01-01T10:00:00Z","type":"session_meta","payload":{"id":"sess-codex-1","cwd":"/work/mill","git":{"branch":"main"}}}`+"\n"+
			`{"timestamp":"2026-01-01T10:00:01Z","type":"turn_context","payload":{"cwd":"/work/mill","model":"codex-demo-1"}}`+"\n"+
			`{"timestamp":"2026-01-01T10:00:02Z","type":"event_msg","payload":{"type":"user_message","message":"Grind the wheat module"}}`+"\n"+
			`{"timestamp":"2026-01-01T10:00:09Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":4321},"last_token_usage":{"input_tokens":100,"output_tokens":20},"model_context_window":128000}}}`+"\n"+
			`{"timestamp":"2026-01-01T10:00:10Z","type":"event_msg","payload":{"type":"task_complete"}}`),
		[]byte(`{"timestamp":"bad-ts","type":"response_item","payload":{"type":"message","role":"invalid-role"}}`),
	)
	f.Fuzz(func(t *testing.T, data []byte) {
		head, lines := splitTranscript(data)
		_ = parseCodex(head, lines)
	})
}

func FuzzParseGemini(f *testing.F) {
	addCommonTranscriptSeeds(f,
		[]byte(`{"sessionId":"7c1e2d3a-0000-4000-8000-00000000a1b2","projectHash":"0f0f","startTime":"2026-01-01T11:00:00.000Z","kind":"main"}`+"\n"+
			`{"id":"m1","timestamp":"2026-01-01T11:00:01.000Z","type":"user","content":[{"text":"count the pears in the cellar"}]}`+"\n"+
			`{"id":"m2","timestamp":"2026-01-01T11:00:05.000Z","type":"gemini","content":"On it.","model":"gemini-demo-pro","tokens":{"input":9000,"output":40,"cached":8000},"toolCalls":[{"id":"t1","status":"executing"}]}`),
		[]byte(`{"$set":{"lastUpdated":"bad"}}`+"\n"+`{"id":"m3","type":"error","content":123}`),
	)
	f.Fuzz(func(t *testing.T, data []byte) {
		head, lines := splitTranscript(data)
		_ = parseGemini(head, lines)
	})
}

func FuzzParseCopilot(f *testing.F) {
	addCommonTranscriptSeeds(f,
		[]byte(`{"type":"session.start","data":{"sessionId":"demo-pear-0001","selectedModel":"copilot-demo-1","context":{"cwd":"/work/pear","branch":"feat/pears"}},"id":"e1","timestamp":"2026-01-01T11:00:00.000Z","parentId":null}`+"\n"+
			`{"type":"user.message","data":{"content":"tally the pears"},"id":"e2","timestamp":"2026-01-01T11:00:02.000Z","parentId":"e1"}`+"\n"+
			`{"type":"assistant.message","data":{"content":"Looking.","model":"copilot-demo-2","toolRequests":[{"toolCallId":"c1"}]},"id":"e4","timestamp":"2026-01-01T11:00:04.000Z","parentId":"e3"}`+"\n"+
			`{"type":"assistant.turn_end","data":{"turnId":"0"},"id":"e8","timestamp":"2026-01-01T11:00:07.100Z","parentId":"e7"}`),
		[]byte(`{"type":"session.error","data":{"context":null}}`),
	)
	f.Fuzz(func(t *testing.T, data []byte) {
		head, lines := splitTranscript(data)
		_ = parseCopilot(head, lines)
	})
}

func FuzzParseQwen(f *testing.F) {
	addCommonTranscriptSeeds(f,
		[]byte(`{"uuid":"u1","sessionId":"qs-0001","timestamp":"2026-01-01T11:00:00.000Z","type":"user","cwd":"/work/pear","gitBranch":"feat/pears","message":{"role":"user","parts":[{"text":"tally the pears"}]}}`+"\n"+
			`{"uuid":"a1","sessionId":"qs-0001","timestamp":"2026-01-01T11:00:03.000Z","type":"assistant","cwd":"/work/pear","model":"qwen-demo-coder","message":{"role":"model","parts":[{"thought":true,"text":"hm"},{"functionCall":{"id":"c1"}}]},"usageMetadata":{"promptTokenCount":12000,"candidatesTokenCount":30,"cachedContentTokenCount":10000,"thoughtsTokenCount":20},"contextWindowSize":131072}`+"\n"+
			`{"uuid":"s1","type":"system","subtype":"ui_telemetry"}`),
		[]byte(`{"type":"tool_result","isSidechain":false,"message":{"parts":[{"text":123}]}}`),
	)
	f.Fuzz(func(t *testing.T, data []byte) {
		_, lines := splitTranscript(data)
		_ = parseQwen(lines)
	})
}

func FuzzParsePi(f *testing.F) {
	addCommonTranscriptSeeds(f,
		[]byte(`{"type":"session","id":"pi-0001","cwd":"/work/pear"}`+"\n"+
			`{"type":"message","message":{"role":"user","content":[{"type":"text","text":"tally the pears"}]}}`+"\n"+
			`{"type":"message","message":{"role":"assistant","model":"pi-demo-1","stopReason":"stop","usage":{"input":100,"output":20,"cacheRead":10,"cacheWrite":5}}}`),
		[]byte(`{"type":"message","message":{"role":"toolResult","content":"ok"}}`),
	)
	f.Fuzz(func(t *testing.T, data []byte) {
		head, lines := splitTranscript(data)
		_ = parsePi(head, lines)
	})
}
