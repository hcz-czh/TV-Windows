// Package parse turns a page address into a playable stream address.
//
// A source may hand back a page rather than a stream: a share page, a
// player page whose real address its own script fetches. The subscription's
// "parses" list says how to get the stream out of one, and this package
// runs the kinds that need no browser.
//
// Java: app/src/main/java/com/fongmi/android/tv/player/parse/ParseJob.java
package parse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"tv-windows/internal/model"
	"tv-windows/internal/net"
)

// Errors a caller reports to the user.
var (
	// ErrNoParse is returned when the page needs a parser the subscription
	// does not define.
	ErrNoParse = errors.New("parse: the subscription has no parser for this address")
	// ErrNeedsBrowser is returned for a parser that only a browser can run.
	ErrNeedsBrowser = errors.New("parse: this parser needs a web view, which this version does not have")
)

// Result is a playable address and the headers it needs.
type Result struct {
	// URL is the stream address.
	URL string
	// Header carries the user agent, referer and cookies the stream wants.
	Header map[string]string
	// From names the parser that answered.
	From string
}

// Parser runs the parsers of a subscription.
//
// It is safe to call from several goroutines: it holds no state of its own
// beyond the client and the list it was built with.
type Parser struct {
	// HTTP fetches the parser's endpoint.
	HTTP *net.Client
	// Parses is the subscription's parser list, in its own order.
	Parses []*model.Parse
}

// New builds a parser list.
func New(client *net.Client, parses []*model.Parse) *Parser {
	return &Parser{HTTP: client, Parses: parses}
}

// ResolveWith is Resolve for one line: it tries the parsers that claim the
// line's flag first, and every other parser after them.
//
// Java: ParseJob is built from VodConfig.getParses(type, flag), so a source
// that names a parser for its m3u8 lines gets that one before the general
// list.
func (p *Parser) ResolveWith(ctx context.Context, page string, header map[string]string, flag string) (*Result, error) {
	if p == nil || flag == "" {
		return p.Resolve(ctx, page, header)
	}
	preferred := p.HeaderFor(flag)
	// HeaderFor returns the whole list when no parser names the flag, so
	// only a narrower list changes the order.
	if len(preferred) == len(p.Parses) {
		return p.Resolve(ctx, page, header)
	}
	narrowed := &Parser{HTTP: p.HTTP, Parses: preferred}
	if result, err := narrowed.Resolve(ctx, page, header); err == nil {
		return result, nil
	}
	// A parser that claims the line can still be down; the rest of the list
	// is the subscription's own fallback, so it is tried next.
	return p.Resolve(ctx, page, header)
}

// Resolve returns the stream address behind a page.
//
// The parsers that need a browser are skipped: their absence is reported
// only when none of the others answered, so a subscription that lists both
// a JSON parser and a page parser still plays.
func (p *Parser) Resolve(ctx context.Context, page string, header map[string]string) (*Result, error) {
	page = strings.TrimSpace(page)
	if page == "" {
		return nil, errors.New("parse: no address to parse")
	}
	if p == nil || p.HTTP == nil {
		return nil, ErrNoParse
	}
	if len(p.Parses) == 0 {
		return nil, ErrNoParse
	}

	// Every parser that can run tries in turn, and each failure is kept:
	// reporting only the last one hides that the others failed too, and a
	// subscription lists several precisely because any of them may be down.
	var failures []error
	for _, item := range p.Parses {
		if item == nil {
			continue
		}
		// Type 1 is the only kind that needs no browser: the parser's
		// endpoint answers with the stream address as JSON.
		if item.GetType() != 1 || strings.TrimSpace(item.URL) == "" {
			continue
		}
		result, err := p.json(ctx, item, page, header)
		if err == nil && result != nil {
			return result, nil
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	if len(failures) > 0 {
		return nil, joinFailures(failures)
	}
	return nil, ErrNeedsBrowser
}

// looksLikePage reports whether a body is HTML rather than JSON.
func looksLikePage(body []byte) bool {
	trimmed := bytes.TrimLeft(body, " \t\r\n")
	return len(trimmed) > 0 && trimmed[0] == '<'
}

// joinFailures reports every parser that failed on one line.
func joinFailures(failures []error) error {
	if len(failures) == 1 {
		return failures[0]
	}
	texts := make([]string, 0, len(failures))
	for _, failure := range failures {
		texts = append(texts, strings.TrimPrefix(failure.Error(), "parse: "))
	}
	return fmt.Errorf("%d 个解析器都失败了\n%s", len(failures), strings.Join(texts, "\n"))
}

// json runs one type 1 parser.
//
// Java: ParseJob.jsonParse, which asks item.url + the page for a JSON
// object and reads "url" out of it, at the top level or under "data".
func (p *Parser) json(ctx context.Context, item *model.Parse, page string, header map[string]string) (*Result, error) {
	endpoint := strings.TrimSpace(item.URL) + page
	// The parser's own headers win over the page's, as Android applies
	// them.
	requestHeader := header
	if own := item.Header(); len(own) > 0 {
		requestHeader = own
	}
	response, err := p.HTTP.Get(ctx, endpoint, requestHeader)
	if err != nil {
		return nil, fmt.Errorf("parse: %s: %w", item.GetName(), err)
	}

	var payload map[string]json.RawMessage
	if err := json.Unmarshal(response.Body, &payload); err != nil {
		// A parser that answers with a page is a page parser however its
		// type is declared: it wants a browser, not another try.
		if looksLikePage(response.Body) {
			return nil, fmt.Errorf("parse: %s 返回的是网页，需要在浏览器里执行", item.GetName())
		}
		return nil, fmt.Errorf("parse: %s: %w", item.GetName(), err)
	}

	stream := jsonString(payload, "url")
	if stream == "" {
		if data, ok := payload["data"]; ok {
			var inner map[string]json.RawMessage
			if json.Unmarshal(data, &inner) == nil {
				stream = jsonString(inner, "url")
			}
		}
	}
	if stream == "" {
		return nil, fmt.Errorf("parse: %s: the answer has no url", item.GetName())
	}
	// A relative answer is resolved against the parser's endpoint, which
	// is where Android's own URL handling would put it.
	if resolved, err := resolveAddress(endpoint, stream); err == nil {
		stream = resolved
	}
	return &Result{
		URL:    stream,
		Header: headerOf(payload, requestHeader),
		From:   item.GetName(),
	}, nil
}

// HeaderFor picks the parser a flag is meant for.
//
// Java: VodConfig.getParses(type, flag), which keeps the parsers whose ext
// lists the flag, and all of them when none does.
func (p *Parser) HeaderFor(flag string) []*model.Parse {
	if p == nil || flag == "" {
		return p.list()
	}
	matched := make([]*model.Parse, 0, len(p.Parses))
	for _, item := range p.list() {
		if item == nil {
			continue
		}
		flags := item.Flags()
		if len(flags) == 0 {
			continue
		}
		for _, have := range flags {
			if strings.EqualFold(strings.TrimSpace(have), flag) {
				matched = append(matched, item)
				break
			}
		}
	}
	if len(matched) == 0 {
		return p.list()
	}
	return matched
}

func (p *Parser) list() []*model.Parse {
	if p == nil {
		return nil
	}
	return p.Parses
}

// needsParse reports whether a player answer still points at a page.
//
// Java: Result.needParse, which is the parse flag the source set, and also
// true whenever the address is plainly not a stream.
func NeedsParse(result *model.Result) bool {
	if result == nil || result.URL == nil {
		return false
	}
	if result.Parse != nil && *result.Parse == 1 {
		return true
	}
	target := result.URL.Current()
	if target == "" {
		target = result.PlayURL
	}
	return IsPageAddress(target)
}

// isPageAddress reports whether an address looks like an HTML page rather
// than a stream.
//
// A stream ends in a known media or playlist extension, or carries one of
// the live suffixes a source adds to a plain address. Everything else is
// treated as a page, which is the safer guess: parsing a stream that
// needed no parsing fails at once and reports the parser's own error,
// while handing a page to the player fails with a message that says
// nothing about the real problem.
func IsPageAddress(target string) bool {
	target = strings.TrimSpace(target)
	if target == "" {
		return false
	}
	lower := strings.ToLower(target)
	// The query string can hold the real path, as in a PHP live endpoint.
	path := lower
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	for _, suffix := range []string{
		".m3u8", ".m3u", ".mp4", ".mkv", ".flv", ".ts", ".avi", ".mov",
		".webm", ".mp3", ".aac", ".m4a", ".mpd", ".rmvb", ".wmv", ".f4v",
		".mpd", ".m4v", ".ogv", ".mpeg", ".mpg",
	} {
		if strings.HasSuffix(path, suffix) {
			return false
		}
	}
	return true
}

// jsonString reads one string field from a decoded object.
func jsonString(fields map[string]json.RawMessage, name string) string {
	raw, ok := fields[name]
	if !ok {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return ""
	}
	return strings.TrimSpace(text)
}

// headerOf builds the stream's headers from the parser's answer, falling
// back to the request's when the answer names none.
//
// Java: ParseJob.getHeader, which keeps only the header names a player can
// use and ignores the rest of the answer.
func headerOf(fields map[string]json.RawMessage, fallback map[string]string) map[string]string {
	header := map[string]string{}
	for name, raw := range fields {
		var value string
		if json.Unmarshal(raw, &value) != nil || value == "" {
			continue
		}
		switch strings.ToLower(name) {
		case "user-agent", "referer", "referrer", "cookie", "ua":
			header[canonicalHeader(name)] = value
		}
	}
	if len(header) == 0 {
		return fallback
	}
	return header
}

// canonicalHeader spells a header name the way net/http does.
func canonicalHeader(name string) string {
	switch strings.ToLower(name) {
	case "ua", "user-agent":
		return "User-Agent"
	case "referer", "referrer":
		return "Referer"
	case "cookie":
		return "Cookie"
	default:
		return name
	}
}

// resolveAddress joins a possibly relative address to its base.
func resolveAddress(base, reference string) (string, error) {
	b, err := url.Parse(base)
	if err != nil {
		return reference, err
	}
	r, err := url.Parse(reference)
	if err != nil {
		return reference, err
	}
	return b.ResolveReference(r).String(), nil
}
