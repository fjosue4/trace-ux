package store

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// Time is the visitor's rrweb timestamp in milliseconds. An unresolved target
// is still a click; never infer its identity from a later DOM state.
type aiReplayEvent struct {
	Time                      int64
	Kind, URL, Element, Label string
	X, Y, NodeID              int64
}

type aiReplayParser struct {
	page    string
	nodes   map[int64]*replayNode
	ids     map[string]*replayNode
	dialogs map[int64]*replayNode
	open    map[int64]aiReplayEvent
	size    int
}

// Keep structure and a small set of naming/visibility attributes only.
// Linked siblings make nextId inserts and subtree removal independent of width.
type replayNode struct {
	ID                              int64
	Type                            int
	TagName, TextContent            string
	Attributes                      map[string]json.RawMessage
	ChildNodes                      []*replayNode
	attr                            map[string]string
	displayNone, visibilityHidden   bool
	parent, first, last, prev, next *replayNode
}

var errReplayLimit = errors.New("invalid or oversized replay tree")

func replayText(s string, limit int) string {
	if len(s) > limit {
		for !utf8.RuneStart(s[limit]) {
			limit--
		}
		s = strings.Clone(s[:limit])
	}
	return strings.TrimSpace(s)
}

func replayPage(s string) string {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return replayText(u.String(), 512)
}

func (p *aiReplayParser) feed(raw json.RawMessage) ([]aiReplayEvent, error) {
	var e struct {
		Type      int
		Timestamp int64
		Data      struct {
			Source, Type int
			ID           int64
			X, Y         float64
			Href         string
			Node         *replayNode
			Adds         []struct {
				ParentID, NextID int64
				Node             *replayNode
			}
			Removes []struct{ ParentID, ID int64 }
			Texts   []struct {
				ID    int64
				Value string
			}
			Attributes []struct {
				ID         int64
				Attributes map[string]json.RawMessage
			}
		}
	}
	if len(raw) > 16<<20 {
		return nil, errReplayLimit
	}
	// Custom and plugin events have unrestricted shapes. Don't interpret
	// their data as rrweb DOM operations, even if keys happen to match.
	var header struct {
		Type int
		Data struct{ Source int }
	}
	err := json.Unmarshal(raw, &header)
	if header.Type != 2 && header.Type != 3 && header.Type != 4 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if header.Type == 3 && header.Data.Source != 0 && header.Data.Source != 2 {
		return nil, nil
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, err
	}
	d := e.Data
	switch e.Type {
	case 4:
		p.page = replayPage(d.Href)
		return nil, nil
	case 2:
		p.nodes = make(map[int64]*replayNode)
		p.ids = make(map[string]*replayNode)
		p.dialogs = make(map[int64]*replayNode)
		p.size = 0
		if err := p.insert(d.Node, nil, nil, 0); err != nil {
			return nil, err
		}
		return p.popups(e.Timestamp, true), nil
	}
	if d.Source == 2 && d.Type == 2 {
		ev := aiReplayEvent{Time: e.Timestamp, URL: p.page, Kind: "click", NodeID: d.ID, X: int64(d.X), Y: int64(d.Y)}
		if target := p.nodes[d.ID]; target != nil {
			control := target
			for n := target; n != nil; n = n.parent {
				if n.Type == 2 && control.Type != 2 {
					control = n
				}
				switch n.TagName {
				case "a", "button", "input", "select", "textarea", "label", "summary", "option":
					control = n
				default:
					switch n.attr["role"] {
					case "button", "link", "menuitem", "tab", "checkbox", "switch", "radio", "option", "combobox":
						control = n
					default:
						continue
					}
				}
				break
			}
			// Decorative icons inside buttons often have aria-hidden. Only
			// inspect the visible control, skipping hidden or masked children.
			if control.visible() {
				ev.Element = control.TagName
				ev.Label = p.label(control, false)
			}
		}
		return append(p.finish(), ev), nil
	}
	if d.Source != 0 || p.nodes == nil {
		return nil, nil
	}
	for _, rm := range d.Removes {
		if n := p.nodes[rm.ID]; n != nil && n.parent != nil && n.parent.ID == rm.ParentID {
			p.remove(n)
		}
	}
	// rrweb can serialize a child separately, before its parent or next
	// sibling. Defer unresolved inserts, with a fixed work bound.
	adds := d.Adds
	for pass := 0; len(adds) > 0 && pass < 32; pass++ {
		left := adds[:0]
		count := len(adds)
		for _, a := range adds {
			parent, next := p.nodes[a.ParentID], p.nodes[a.NextID]
			if parent == nil || (a.NextID > 0 && (next == nil || next.parent != parent)) {
				left = append(left, a)
				continue
			}
			depth := 1
			for n := parent; n != nil; n = n.parent {
				depth++
			}
			if err := p.insert(a.Node, parent, next, depth); err != nil {
				return nil, err
			}
		}
		adds = left
		if len(left) == count {
			break
		}
	}
	for _, t := range d.Texts {
		if n := p.nodes[t.ID]; n != nil && n.Type == 3 {
			s := replayText(t.Value, 512)
			p.size += len(s) - len(n.TextContent)
			n.TextContent = s
		}
	}
	for _, a := range d.Attributes {
		if n := p.nodes[a.ID]; n != nil {
			p.patch(n, a.Attributes)
		}
	}
	if p.size > 16<<20 || len(p.dialogs) > 256 {
		return nil, errReplayLimit
	}
	return p.popups(e.Timestamp, false), nil
}

func (p *aiReplayParser) insert(n, parent, next *replayNode, depth int) error {
	if n == nil || n.ID <= 0 {
		return nil
	}
	if depth > 256 || len(p.nodes) >= 100000 || p.nodes[n.ID] != nil {
		return errReplayLimit
	}
	p.nodes[n.ID] = n
	n.parent = parent
	if parent != nil {
		n.prev, n.next = parent.last, next
		if next != nil {
			n.prev = next.prev
			next.prev = n
		} else {
			parent.last = n
		}
		if n.prev == nil {
			parent.first = n
		} else {
			n.prev.next = n
		}
	}
	n.TagName = strings.ToLower(replayText(n.TagName, 48))
	if n.Type != 3 {
		n.TextContent = ""
	} else {
		n.TextContent = replayText(n.TextContent, 512)
	}
	p.size += len(n.TextContent)
	p.patch(n, n.Attributes)
	n.Attributes = nil
	if p.size > 16<<20 || len(p.dialogs) > 256 {
		return errReplayLimit
	}
	for _, child := range n.ChildNodes {
		if err := p.insert(child, n, nil, depth+1); err != nil {
			return err
		}
	}
	n.ChildNodes = nil
	return nil
}

func (p *aiReplayParser) remove(n *replayNode) {
	for n.first != nil {
		p.remove(n.first)
	}
	if n.prev != nil {
		n.prev.next = n.next
	} else {
		n.parent.first = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	} else {
		n.parent.last = n.prev
	}
	if id := n.attr["id"]; p.ids[id] == n {
		delete(p.ids, id)
	}
	p.size -= len(n.TextContent)
	for _, v := range n.attr {
		p.size -= len(v)
	}
	delete(p.nodes, n.ID)
	delete(p.dialogs, n.ID)
}

func (p *aiReplayParser) patch(n *replayNode, attrs map[string]json.RawMessage) {
	if n.Type != 2 {
		return
	}
	if id := n.attr["id"]; p.ids[id] == n {
		delete(p.ids, id)
	}
	for k, raw := range attrs {
		switch k {
		case "id", "class", "role", "aria-labelledby", "aria-label", "aria-hidden", "aria-modal", "title", "alt", "open", "hidden", "inert", "style", "data-state", "contenteditable", "trace-ux-mask", "data-trace-ux-mask":
		default:
			continue
		}
		if k == "style" {
			n.patchStyle(raw)
			continue
		}
		if n.attr == nil {
			n.attr = map[string]string{}
		}
		p.size -= len(n.attr[k])
		delete(n.attr, k)
		if string(raw) == "null" {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) != nil && string(raw) == "true" {
			s = "true"
		}
		n.attr[k] = replayText(s, 512)
		p.size += len(n.attr[k])
	}
	if id := n.attr["id"]; id != "" {
		p.ids[id] = n
	}
	switch n.attr["role"] {
	case "dialog", "alertdialog", "menu":
		p.dialogs[n.ID] = n
	default:
		if n.TagName == "dialog" || n.attr["aria-modal"] == "true" || n.class("modal", "popup", "dialog") {
			p.dialogs[n.ID] = n
		} else {
			delete(p.dialogs, n.ID)
		}
	}
}

func (n *replayNode) patchStyle(raw json.RawMessage) {
	// rrweb emits either a whole inline style string or changed properties.
	// An unrelated style diff must not make a hidden dialog appear.
	set := func(key, value string) {
		v, _, _ := strings.Cut(value, "!")
		v = strings.ToLower(strings.TrimSpace(v))
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "display":
			n.displayNone = v == "none"
		case "visibility":
			n.visibilityHidden = v == "hidden" || v == "collapse"
		}
	}
	if len(raw) > 0 && raw[0] == '{' {
		var props map[string]json.RawMessage
		if json.Unmarshal(raw, &props) != nil {
			return
		}
		for _, prop := range []string{"display", "visibility"} {
			v, ok := props[prop]
			if !ok {
				continue
			}
			var value string
			if len(v) > 0 && v[0] == '[' {
				var pair [2]string
				_ = json.Unmarshal(v, &pair)
				value = pair[0]
			} else {
				_ = json.Unmarshal(v, &value)
			}
			set(prop, value)
		}
		return
	}
	n.displayNone, n.visibilityHidden = false, false
	var css string
	if json.Unmarshal(raw, &css) == nil {
		for rule := range strings.SplitSeq(css, ";") {
			k, v, _ := strings.Cut(rule, ":")
			set(k, v)
		}
	}
}

func (n *replayNode) class(names ...string) bool {
	for _, c := range strings.Fields(n.attr["class"]) {
		if slices.Contains(names, c) {
			return true
		}
	}
	return false
}

func (n *replayNode) hidden() bool {
	switch n.TagName {
	case "script", "style", "noscript", "template", "textarea":
		return true
	}
	for _, k := range []string{"hidden", "inert", "trace-ux-mask", "data-trace-ux-mask"} {
		if _, ok := n.attr[k]; ok {
			return true
		}
	}
	if v, ok := n.attr["contenteditable"]; ok && v != "false" {
		return true
	}
	if _, ok := n.attr["open"]; n.TagName == "dialog" && !ok {
		return true
	}
	return n.attr["aria-hidden"] == "true" || n.attr["data-state"] == "closed" ||
		n.class("hidden", "d-none", "trace-ux-mask", "trace-ux-block", "trace-ux-ignore", "rr-block", "rr-mask") ||
		n.displayNone || n.visibilityHidden
}

func (n *replayNode) visible() bool {
	for ; n != nil; n = n.parent {
		if n.hidden() {
			return false
		}
	}
	return true
}

func (p *aiReplayParser) label(n *replayNode, dialog bool) string {
	if v := n.attr["aria-label"]; v != "" {
		return replayText(v, 256)
	}
	if ids := n.attr["aria-labelledby"]; ids != "" {
		var labels []string
		for _, id := range strings.Fields(ids) {
			if ref := p.ids[id]; ref != nil && ref.visible() {
				labels = append(labels, ref.text())
			}
			if len(labels) >= 4 {
				break
			}
		}
		return replayText(strings.Join(labels, " "), 256)
	}
	if dialog {
		var title string
		n.visit(func(child *replayNode) bool {
			if child == n {
				return true
			}
			switch child.TagName {
			case "h1", "h2", "h3", "h4", "h5", "h6":
			default:
				if child.attr["role"] != "heading" && !child.class("modal-title", "dialog-title", "popup-title") {
					return true
				}
			}
			title = child.text()
			return false
		})
		if title != "" {
			return title
		}
	} else {
		// Never flatten generic containers, tables or arbitrary content into a
		// click label. Text is useful on controls and short inline targets.
		switch n.TagName {
		case "input", "select", "textarea":
		case "a", "button", "summary", "option", "label", "span", "strong", "small", "b", "i", "em", "img":
			if text := n.text(); text != "" {
				return text
			}
		default:
			switch n.attr["role"] {
			case "button", "link", "menuitem", "tab", "checkbox", "switch", "radio", "option", "combobox":
				if text := n.text(); text != "" {
					return text
				}
			}
		}
	}
	return replayText(n.attr["title"], 256)
}

// Bound traversal even when the click was on a large container.
func (n *replayNode) visit(fn func(*replayNode) bool) {
	left := 128
	var walk func(*replayNode) bool
	walk = func(x *replayNode) bool {
		left--
		if left < 0 {
			return false
		}
		if x.hidden() {
			return true
		}
		if !fn(x) {
			return false
		}
		for child := x.first; child != nil; child = child.next {
			if !walk(child) {
				return false
			}
		}
		return true
	}
	walk(n)
}

func (n *replayNode) text() string {
	var out strings.Builder
	n.visit(func(child *replayNode) bool {
		t := child.TextContent
		if child.TagName == "img" {
			t = child.attr["alt"]
		}
		if t != "" {
			if out.Len() > 0 {
				out.WriteByte(' ')
			}
			out.WriteString(t)
		}
		return out.Len() < 256
	})
	return replayText(strings.Join(strings.Fields(out.String()), " "), 256)
}

// A heading can arrive in a later mutation than the dialog container.
// Preserve the observed open time and flush once, even if no title arrives.
func (p *aiReplayParser) popups(ts int64, snapshot bool) []aiReplayEvent {
	active := make(map[int64]aiReplayEvent)
	var out []aiReplayEvent
	for id, n := range p.dialogs {
		if !n.visible() {
			continue
		}
		ev, exists := p.open[id]
		if !exists {
			ev = aiReplayEvent{Time: ts, Kind: "popup", Element: n.TagName, NodeID: id, URL: p.page}
			if snapshot {
				ev.Kind = "popup_visible"
			}
		}
		if !exists || ev.Label == "" && ev.Kind != "" || snapshot {
			title := p.label(n, true)
			if exists && snapshot && ev.Label != "" && ev.Label != title {
				ev = aiReplayEvent{Time: ts, Kind: "popup_visible", Element: n.TagName, NodeID: id, URL: p.page}
			}
			ev.Label = title
			if ev.Kind != "" && (title != "" || ts-ev.Time >= 1000) {
				out = append(out, ev)
				ev.Kind = ""
			}
		}
		active[id] = ev
	}
	for id, ev := range p.open {
		if _, ok := active[id]; !ok && ev.Kind != "" {
			out = append(out, ev)
		}
	}
	p.open = active
	sortReplayPopups(out)
	return out
}

func (p *aiReplayParser) finish() []aiReplayEvent {
	var out []aiReplayEvent
	for id, ev := range p.open {
		if ev.Kind != "" {
			out = append(out, ev)
			ev.Kind = ""
			p.open[id] = ev
		}
	}
	sortReplayPopups(out)
	return out
}

func sortReplayPopups(out []aiReplayEvent) {
	slices.SortFunc(out, func(a, b aiReplayEvent) int {
		return cmp.Or(cmp.Compare(a.Time, b.Time), cmp.Compare(a.NodeID, b.NodeID))
	})
}
