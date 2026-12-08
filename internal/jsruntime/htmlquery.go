package jsruntime

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/dop251/goja"
	"golang.org/x/net/html"
)

// host.htmlQuery runs a small, declarative scraping plan over one page. Sources
// use it instead of cheerio when a site is simple, and the limits below are
// what keeps a bad plan from eating memory.
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/utils/HtmlQuery.java
const (
	htmlMaxInput   = 2 * 1024 * 1024
	htmlMaxPlan    = 16 * 1024
	htmlMaxQueries = 16
	htmlMaxRows    = 1024
	htmlMaxFields  = 32
	htmlMaxOutput  = 1024 * 1024
)

// htmlField is one column of a query.
type htmlField struct {
	name      string
	selector  string
	attribute string
	all       bool
}

// htmlQuery is one named row selection.
type htmlQuery struct {
	name     string
	selector string
	maxRows  int
	fields   []htmlField
}

// bridgeHTMLQuery serves host.htmlQuery. Android binds it synchronously and
// hands back a parsed object, so a bad plan throws instead of rejecting a
// promise: a source calls it as `const doc = htmlQuery(html, plan)`.
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/method/Global.java:241
func (h *Host) bridgeHTMLQuery(call goja.FunctionCall) goja.Value {
	source := call.Argument(0).String()
	plan, err := jsonArgument(h.vm, call.Argument(1))
	if err != nil {
		h.raise(err)
	}
	result, err := runHTMLQuery(source, plan)
	if err != nil {
		h.raise(err)
	}
	value, err := h.vm.RunString("(" + result + ")")
	if err != nil {
		h.raise(newJSError("IllegalArgumentException", "Invalid HTML query output"))
	}
	return value
}

// raise throws from a synchronous bridge method.
func (h *Host) raise(err error) {
	panic(h.vm.ToValue(err.Error()))
}

// runHTMLQuery validates the plan and renders the rows as JSON.
func runHTMLQuery(source, plan string) (string, error) {
	if len(source) > htmlMaxInput {
		return "", newJSError("IllegalArgumentException", "HTML input must be a string of at most 2097152 UTF-16 characters")
	}
	queries, err := parseHTMLQueries(plan)
	if err != nil {
		return "", err
	}
	document, err := goquery.NewDocumentFromReader(strings.NewReader(source))
	if err != nil {
		return "", newJSError("IllegalArgumentException", "Invalid HTML input")
	}
	var out bytes.Buffer
	out.WriteByte('{')
	for index, query := range queries {
		if index > 0 {
			out.WriteByte(',')
		}
		out.WriteString(quoteJSON(query.name))
		out.WriteByte(':')
		if err := writeHTMLRows(&out, document, query); err != nil {
			return "", err
		}
	}
	out.WriteByte('}')
	if out.Len() > htmlMaxOutput {
		return "", newJSError("IllegalArgumentException", "HTML query output exceeds 1048576 characters")
	}
	return out.String(), nil
}

// parseHTMLQueries validates the plan object.
func parseHTMLQueries(plan string) ([]htmlQuery, error) {
	if len(plan) > htmlMaxPlan {
		return nil, newJSError("IllegalArgumentException", "HTML query plan exceeds 16384 characters")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(plan), &raw); err != nil || raw == nil {
		return nil, newJSError("IllegalArgumentException", "HTML query plan must be a JSON object")
	}
	for key := range raw {
		if key != "queries" {
			return nil, newJSError("IllegalArgumentException", "Unknown HTML query option: "+key)
		}
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw["queries"], &entries); err != nil {
		return nil, newJSError("IllegalArgumentException", "HTML query requires 1..16 queries")
	}
	if len(entries) == 0 || len(entries) > htmlMaxQueries {
		return nil, newJSError("IllegalArgumentException", "HTML query requires 1..16 queries")
	}
	queries := make([]htmlQuery, 0, len(entries))
	for name, body := range entries {
		query, err := parseHTMLQuery(name, body)
		if err != nil {
			return nil, err
		}
		queries = append(queries, query)
	}
	return queries, nil
}

// parseHTMLQuery validates one query.
func parseHTMLQuery(name string, body json.RawMessage) (htmlQuery, error) {
	if name == "" || len(name) > 128 {
		return htmlQuery{}, newJSError("IllegalArgumentException", "Invalid HTML query")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		return htmlQuery{}, newJSError("IllegalArgumentException", "Invalid HTML query")
	}
	for key := range raw {
		switch key {
		case "selector", "fields", "maxRows":
		default:
			return htmlQuery{}, newJSError("IllegalArgumentException", "Unknown HTML query option: "+key)
		}
	}
	selector, ok := stringValue(raw["selector"])
	if !ok || strings.TrimSpace(selector) == "" {
		return htmlQuery{}, newJSError("IllegalArgumentException", "HTML query selector must be a non-empty string")
	}
	maxRows := htmlMaxRows
	if value, ok := raw["maxRows"]; ok {
		number, ok := jsonInt(value)
		if !ok || number < 1 || number > htmlMaxRows {
			return htmlQuery{}, newJSError("IllegalArgumentException", "maxRows must be an integer from 1 to 1024")
		}
		maxRows = number
	}
	fields, err := parseHTMLFields(raw["fields"])
	if err != nil {
		return htmlQuery{}, err
	}
	return htmlQuery{name: name, selector: selector, maxRows: maxRows, fields: fields}, nil
}

// parseHTMLFields validates the field map.
func parseHTMLFields(body json.RawMessage) ([]htmlField, error) {
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, newJSError("IllegalArgumentException", "HTML query requires 1..32 fields")
	}
	if len(entries) == 0 || len(entries) > htmlMaxFields {
		return nil, newJSError("IllegalArgumentException", "HTML query requires 1..32 fields")
	}
	fields := make([]htmlField, 0, len(entries))
	for name, raw := range entries {
		if name == "" || len(name) > 128 {
			return nil, newJSError("IllegalArgumentException", "Invalid HTML query field")
		}
		var options map[string]json.RawMessage
		if err := json.Unmarshal(raw, &options); err != nil || options == nil {
			return nil, newJSError("IllegalArgumentException", "Invalid HTML query field")
		}
		for key := range options {
			switch key {
			case "selector", "attribute", "all":
			default:
				return nil, newJSError("IllegalArgumentException", "Unknown HTML query option: "+key)
			}
		}
		field := htmlField{name: name}
		if value, ok := options["selector"]; ok {
			text, ok := stringValue(value)
			if !ok || strings.TrimSpace(text) == "" {
				return nil, newJSError("IllegalArgumentException", "HTML query selector must be a non-empty string")
			}
			field.selector = text
		}
		if value, ok := options["attribute"]; ok {
			text, ok := stringValue(value)
			if !ok || strings.TrimSpace(text) == "" {
				return nil, newJSError("IllegalArgumentException", "HTML query attribute must be a non-empty string")
			}
			field.attribute = text
		}
		if value, ok := options["all"]; ok {
			var flag bool
			if err := json.Unmarshal(value, &flag); err != nil {
				return nil, newJSError("IllegalArgumentException", "HTML query all must be boolean")
			}
			field.all = flag
		}
		fields = append(fields, field)
	}
	return fields, nil
}

// writeHTMLRows renders one query's rows.
func writeHTMLRows(out *bytes.Buffer, document *goquery.Document, query htmlQuery) error {
	selection := document.Find(query.selector)
	if selection.Length() > query.maxRows {
		return newJSError("IllegalArgumentException", "HTML query exceeds maxRows: "+query.name)
	}
	out.WriteByte('[')
	for index := range selection.Nodes {
		if index > 0 {
			out.WriteByte(',')
		}
		out.WriteByte('{')
		row := selection.Eq(index)
		for position, field := range query.fields {
			if position > 0 {
				out.WriteByte(',')
			}
			out.WriteString(quoteJSON(field.name))
			out.WriteByte(':')
			if err := writeHTMLField(out, row, field); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	}
	out.WriteByte(']')
	return nil
}

// writeHTMLField renders one cell, matching the Java behaviour of returning
// null for a missing node or attribute.
func writeHTMLField(out *bytes.Buffer, row *goquery.Selection, field htmlField) error {
	target := row
	if field.selector != "" {
		target = row.Find(field.selector)
	}
	if field.all {
		out.WriteByte('[')
		target.Each(func(index int, item *goquery.Selection) {
			if index > 0 {
				out.WriteByte(',')
			}
			writeHTMLValue(out, item, field)
		})
		out.WriteByte(']')
		return nil
	}
	if target.Length() == 0 {
		out.WriteString("null")
		return nil
	}
	writeHTMLValue(out, target.First(), field)
	return nil
}

// writeHTMLValue writes one node's text or attribute.
func writeHTMLValue(out *bytes.Buffer, node *goquery.Selection, field htmlField) {
	if node.Length() == 0 || len(node.Nodes) == 0 {
		out.WriteString("null")
		return
	}
	if field.attribute != "" {
		value, ok := node.Attr(field.attribute)
		if !ok {
			out.WriteString("null")
			return
		}
		out.WriteString(quoteJSON(value))
		return
	}
	out.WriteString(quoteJSON(nodeText(node.Nodes[0])))
}

// nodeText collects text and script data like jsoup's wholeText traversal.
func nodeText(root *html.Node) string {
	var builder strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		switch node.Type {
		case html.TextNode:
			builder.WriteString(node.Data)
		case html.ElementNode:
			if node.Data == "script" || node.Data == "style" {
				for child := node.FirstChild; child != nil; child = child.NextSibling {
					if child.Type == html.TextNode {
						builder.WriteString(child.Data)
					}
				}
				return
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	return builder.String()
}

// stringValue reads a JSON string.
func stringValue(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return "", false
	}
	return text, true
}

// jsonInt reads an integral JSON number.
func jsonInt(raw json.RawMessage) (int, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed[0] == '"' {
		return 0, false
	}
	value, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || value != float64(int64(value)) {
		return 0, false
	}
	return int(value), true
}

// quoteJSON renders a Go string as a JSON string literal.
func quoteJSON(text string) string {
	data, err := json.Marshal(text)
	if err != nil {
		return `""`
	}
	return string(data)
}
