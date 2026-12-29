package main

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Drop entire private branches, including dynamic keys such as email addresses.
// Only the detail tool can load Extra. Never apply a caller-selected JSON path.
var aiPrivateField = regexp.MustCompile(`(?i)customer|contact|address|e_?mail|phone|surname|given_?name|family_?name|social_?security|date_?of_?birth|postal|passport|birthdate|user_?id|user_?data|ip_?address|mobile|recipient|sender|first_?name|last_?name|full_?name|user_?name|display_?name|person|profile|password|passwd|secret|credential|auth|token|cookie|headers?|api_?key|private_?key|session_?id|purchase|order|payment|card|amount|price|total|billing|shipping|invoice|transaction|receipt|product|items|cart|account|visitor|payload|body|attachments?|(^|_)(to|from|cc|bcc|name|user|ip|key|signature|zip|dob|ssn)($|_)`)
var aiKeySeparators = regexp.MustCompile(`[. -]+`)
var aiFieldName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_. -]{0,63}$`)
var aiPersonalText = regexp.MustCompile(`(?i)\+?[0-9](?:[ ()-]*[0-9]){6,}|(?:[$€£]|USD\s*)[0-9,.]+|\b(?:customer|contact|order|purchase|phone|address|payment|email|name|recipient|sender|body|account|card|amount)[ _-]*(?:id|number)?["']?\s*[:=#].*`)

func diagnosticText(value string) string {
	return aiPersonalText.ReplaceAllString(aiRedact(value), "[redacted]")
}

// Flatten in stable order so pagination never returns a raw object, and mask
// a whole value before splitting it to avoid exposing parts of a credential.
func aiLogDetails(row object, offset, limit int) {
	raw, _ := row["raw_extra"].(string)
	message, _ := row["raw_message"].(string)
	delete(row, "raw_extra")
	delete(row, "raw_message")
	row["has_extra"] = raw != ""
	page := make([]object, 0, limit)
	index := 0
	add := func(path string, value any) bool {
		if index >= offset {
			if len(page) == limit {
				if index <= 10000 {
					row["next_offset"] = index
				} else {
					row["omitted_fields"] = true
				}
				return false
			}
			page = append(page, object{"path": path, "value": value})
		}
		index++
		return true
	}
	addText := func(path, text string) bool {
		for len(text) > 512 {
			n := 512
			for !utf8.RuneStart(text[n]) {
				n--
			}
			if !add(path, text[:n]) {
				return false
			}
			text = text[n:]
		}
		return add(path, text)
	}
	var walk func(string, any, int) bool
	walk = func(path string, v any, depth int) bool {
		if depth > 16 || len(path) > 200 {
			row["omitted_fields"] = true
			return true
		}
		switch x := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for key := range x {
				if !aiFieldName.MatchString(key) || aiPrivateField.MatchString(aiKeySeparators.ReplaceAllString(key, "_")) || diagnosticText(key) != key {
					row["omitted_fields"] = true
					continue
				}
				keys = append(keys, key)
			}
			slices.Sort(keys)
			for _, key := range keys {
				if !walk(path+"."+key, x[key], depth+1) {
					return false
				}
			}
		case []any:
			for i, item := range x {
				if !walk(path+"["+strconv.Itoa(i)+"]", item, depth+1) {
					return false
				}
			}
		case string:
			// Some services store a JSON pipeline as a string.
			text := strings.TrimSpace(x)
			if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
				var nested any
				if json.Unmarshal([]byte(text), &nested) == nil {
					return walk(path, nested, depth+1)
				}
			}
			return addText(path, diagnosticText(x))
		default:
			return add(path, v)
		}
		return true
	}
	var extra any
	if raw != "" {
		if json.Unmarshal([]byte(raw), &extra) != nil {
			row["extra_unavailable"] = true
		} else {
			walk("extra", extra, 0)
		}
	}
	message = diagnosticText(message)
	if len(message) > 1024 {
		n := 1024
		for !utf8.RuneStart(message[n]) {
			n--
		}
		if row["next_offset"] == nil {
			addText("message_continued", message[n:])
		}
		message = message[:n]
	}
	row["extra"] = page
	row["message"] = message
}
