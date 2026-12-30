package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func replayFeed(t *testing.T, p *aiReplayParser, raw string, want int) []aiReplayEvent {
	t.Helper()
	events, err := p.feed(json.RawMessage(raw))
	if err != nil || len(events) != want {
		t.Fatalf("feed %s: %v, %#v", raw, err, events)
	}
	return events
}

func TestReplayParserClickAtMutationTime(t *testing.T) {
	var p aiReplayParser
	click := `{"type":3,"timestamp":100,"data":{"source":2,"type":2,"id":4,"x":314,"y":10}}`
	if before := replayFeed(t, &p, click, 1)[0]; before.Element != "" || before.Label != "" {
		t.Fatal(before)
	}
	replayFeed(t, &p, `{"type":4,"data":{"href":"https://user:pw@shop.example/contacts?q=private#token"}}`, 0)
	replayFeed(t, &p, `{"type":2,"data":{"node":{"id":1,"type":0,"childNodes":[
		{"id":2,"type":2,"tagName":"BUTTON","childNodes":[
			{"id":3,"type":3,"textContent":"Import"},
			{"id":4,"type":2,"tagName":"span"}]}
	]}}}`, 0)
	replayFeed(t, &p, `{"type":3,"data":{"source":0,"adds":[{"parentId":2,"nextId":3,"node":{"type":3,"id":5,"textContent":"Bulk "}}]}}`, 0)
	event := replayFeed(t, &p, click, 1)[0]
	if event != (aiReplayEvent{Kind: "click", Time: 100, URL: "https://shop.example/contacts", Element: "button", Label: "Bulk Import", X: 314, Y: 10, NodeID: 4}) {
		t.Fatal(event)
	}
	replayFeed(t, &p, `{"type":3,"data":{"source":0,"texts":[{"id":3,"value":"Export"}]}}`, 0)
	if got := replayFeed(t, &p, click, 1)[0].Label; got != "Bulk Export" {
		t.Fatal(got)
	}
	replayFeed(t, &p, `{"type":3,"data":{"source":0,"attributes":[{"id":2,"attributes":{"aria-label":"Download"}}]}}`, 0)
	if got := replayFeed(t, &p, click, 1)[0].Label; got != "Download" {
		t.Fatal(got)
	}
	replayFeed(t, &p, `{"type":3,"data":{"source":0,"removes":[{"parentId":1,"id":2}]}}`, 0)
	if after := replayFeed(t, &p, click, 1)[0]; after.Label != "" || after.Element != "" {
		t.Fatal(after)
	}
	replayFeed(t, &p, `{"type":3,"data":{"source":2,"type":5,"id":4}}`, 0)
	replayFeed(t, &p, `{"type":5,"data":{"type":"custom","source":"external"}}`, 0)
}

func TestReplayParserPopupLifecycle(t *testing.T) {
	var p aiReplayParser
	snapshot := `{"type":2,"timestamp":10,"data":{"node":{"id":1,"type":0,"childNodes":[{"id":2,"type":2,"tagName":"div","attributes":{"role":"dialog","aria-label":"Settings"}}]}}}`
	ev := replayFeed(t, &p, snapshot, 1)[0]
	if ev.Kind != "popup_visible" || ev.Label != "Settings" {
		t.Fatal(ev)
	}
	replayFeed(t, &p, snapshot, 0)
	replayFeed(t, &p, `{"type":3,"timestamp":20,"data":{"source":0,"adds":[{"parentId":1,"node":{"id":3,"type":2,"tagName":"dialog","attributes":{"aria-labelledby":"title"}}}]}}`, 0)
	replayFeed(t, &p, `{"type":3,"timestamp":30,"data":{"source":0,"attributes":[{"id":3,"attributes":{"open":""}}]}}`, 0)
	ev = replayFeed(t, &p, `{"type":3,"timestamp":40,"data":{"source":0,"adds":[
		{"parentId":4,"node":{"id":5,"type":3,"textContent":"Bulk Add Contact Groups"}},
		{"parentId":3,"node":{"id":4,"type":2,"tagName":"h2","attributes":{"id":"title"}}}
	]}}`, 1)[0]
	if ev.Time != 30 || ev.Label != "Bulk Add Contact Groups" || ev.Kind != "popup" || ev.NodeID != 3 {
		t.Fatal(ev)
	}
	replayFeed(t, &p, `{"type":3,"timestamp":50,"data":{"source":0,"attributes":[{"id":3,"attributes":{"open":null}}]}}`, 0)
	ev = replayFeed(t, &p, `{"type":3,"timestamp":60,"data":{"source":0,"attributes":[{"id":3,"attributes":{"open":true,"aria-labelledby":null}}]}}`, 1)[0]
	if ev.Time != 60 || ev.Label != "Bulk Add Contact Groups" {
		t.Fatal(ev)
	}
	replayFeed(t, &p, `{"type":3,"timestamp":70,"data":{"source":0,"adds":[{"parentId":1,"node":{"id":6,"type":2,"tagName":"div","attributes":{"role":"alertdialog"}}}]}}`, 0)
	if events := p.finish(); len(events) != 1 || events[0].Time != 70 || events[0].Label != "" || len(p.finish()) != 0 {
		t.Fatal(events)
	}
}

func TestReplayParserPrivateText(t *testing.T) {
	var p aiReplayParser
	replayFeed(t, &p, `{"type":2,"data":{"node":{"type":0,"id":1,"childNodes":[
		{"id":2,"type":2,"tagName":"button","childNodes":[
			{"id":3,"type":2,"tagName":"input","attributes":{"value":"private"}},
			{"id":4,"type":2,"tagName":"textarea","childNodes":[{"id":5,"type":3,"textContent":"private"}]},
			{"id":6,"type":2,"tagName":"span","attributes":{"class":"trace-ux-mask","aria-label":"private"},"childNodes":[{"id":7,"type":3,"textContent":"private"}]},
			{"id":8,"type":3,"textContent":"Save"}]}
	]}}}`, 0)
	replayFeed(t, &p, `{"type":3,"data":{"source":5,"id":3,"text":"private"}}`, 0)
	click := `{"type":3,"data":{"source":2,"type":2,"id":2}}`
	if got := replayFeed(t, &p, click, 1)[0].Label; got != "Save" {
		t.Fatal(got)
	}
	replayFeed(t, &p, `{"type":3,"data":{"source":0,"attributes":[{"id":2,"attributes":{"data-trace-ux-mask":"","aria-label":"private"}}]}}`, 0)
	if got := replayFeed(t, &p, click, 1)[0].Label; got != "" {
		t.Fatal(got)
	}
	replayFeed(t, &p, `{"type":2,"data":{"node":{"id":1,"type":0}}}`, 0)
	if got := replayFeed(t, &p, click, 1)[0].Element; got != "" {
		t.Fatal(got)
	}
	if _, err := p.feed([]byte(`{"type":2,"data":{"node":{"id":1,"childNodes":[{"id":1}]}}}`)); err == nil {
		t.Fatal("duplicate id accepted")
	}
	if _, err := p.feed([]byte(strings.Repeat(" ", 16<<20+1))); err == nil {
		t.Fatal("oversized event accepted")
	}
}

func TestReplayParserStyleAndUnrelatedEvents(t *testing.T) {
	var p aiReplayParser
	replayFeed(t, &p, `{"type":2,"data":{"node":{"id":1,"type":0,"childNodes":[
		{"id":2,"type":2,"tagName":"div","attributes":{"style":"display: none","role":"dialog","aria-label":"Import"}},
		{"id":3,"type":2,"tagName":"div","childNodes":[{"id":4,"type":3,"textContent":"private customer info"}]},
		{"id":5,"type":2,"tagName":"button","childNodes":[{"type":3,"id":6,"textContent":"Confirm"},{"type":2,"id":7,"tagName":"svg","attributes":{"aria-hidden":"true"}}]}
	]}}}`, 0)
	replayFeed(t, &p, `{"type":3,"data":{"source":9,"type":"canvas","id":"opaque","attributes":{}}}`, 0)
	replayFeed(t, &p, `{"type":3,"data":{"source":7,"type":"play"}}`, 0)
	replayFeed(t, &p, `{"type":3,"data":{"source":0,"attributes":[{"id":2,"attributes":{"style":{"color":"red"}}}]}}`, 0)
	event := replayFeed(t, &p, `{"type":3,"data":{"source":0,"attributes":[{"id":2,"attributes":{"style":{"display":["block","important"]}}}]}}`, 1)[0]
	if event.Label != "Import" || event.Kind != "popup" {
		t.Fatal(event)
	}
	if got := replayFeed(t, &p, `{"type":3,"data":{"source":2,"type":2,"id":3}}`, 1)[0]; got.Element != "div" || got.Label != "" {
		t.Fatal(got)
	}
	if got := replayFeed(t, &p, `{"type":3,"data":{"source":2,"type":2,"id":7}}`, 1)[0]; got.Element != "button" || got.Label != "Confirm" {
		t.Fatal(got)
	}
}
