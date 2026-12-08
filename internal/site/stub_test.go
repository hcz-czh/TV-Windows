package site_test

import (
	"context"
	"encoding/base64"

	"tv-windows/internal/model"
	"tv-windows/internal/spider"
)

// decodeStdURL decodes the URL-safe, unpadded base64 the protocol uses for a
// type 4 site's ext.
func decodeStdURL(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}

// newLoader wraps one stub factory in the loader the API talks to.
func newLoader(factory spider.Factory) *spider.Loader {
	return spider.NewLoader(factory)
}

// stubFactory hands out one spider for every site.
type stubFactory struct {
	spider *stubSpider
}

func (f *stubFactory) Supports(*model.Site) bool { return true }

func (f *stubFactory) Create(ctx context.Context, site *model.Site) (spider.Spider, error) {
	if f.spider == nil {
		f.spider = &stubSpider{}
	}
	f.spider.site = site
	return f.spider, nil
}

// stubSpider is a spider whose answers are provided by the test. Every hook
// that is nil answers with an empty document, matching the Java base class.
type stubSpider struct {
	site       *model.Site
	init       func(extend string) error
	home       string
	video      string
	category   func(tid, page string, filter bool, extend map[string]string) string
	search     func(keyword string, quick bool, page string) string
	detail     func(ids []string) string
	player     func(flag, id string, vip []string) string
	action     func(action string) string
	live       func(url string) string
	closed     bool
	initCalled bool
}

func (s *stubSpider) Init(_ context.Context, extend string) error {
	s.initCalled = true
	if s.init != nil {
		return s.init(extend)
	}
	return nil
}

func (s *stubSpider) HomeContent(context.Context, bool) (string, error) {
	if s.home != "" {
		return s.home, nil
	}
	return `{"class":[]}`, nil
}

func (s *stubSpider) HomeVideoContent(context.Context) (string, error) {
	if s.video != "" {
		return s.video, nil
	}
	return `{"list":[]}`, nil
}

func (s *stubSpider) CategoryContent(_ context.Context, tid, page string, filter bool, extend map[string]string) (string, error) {
	if s.category != nil {
		return s.category(tid, page, filter, extend), nil
	}
	return `{"list":[]}`, nil
}

func (s *stubSpider) DetailContent(_ context.Context, ids []string) (string, error) {
	if s.detail != nil {
		return s.detail(ids), nil
	}
	return `{"list":[]}`, nil
}

func (s *stubSpider) SearchContent(_ context.Context, keyword string, quick bool, page string) (string, error) {
	if s.search != nil {
		return s.search(keyword, quick, page), nil
	}
	return `{"list":[]}`, nil
}

func (s *stubSpider) PlayerContent(_ context.Context, flag, id string, vip []string) (string, error) {
	if s.player != nil {
		return s.player(flag, id, vip), nil
	}
	return `{}`, nil
}

func (s *stubSpider) LiveContent(_ context.Context, rawURL string) (string, error) {
	if s.live != nil {
		return s.live(rawURL), nil
	}
	return "", nil
}

func (s *stubSpider) Action(_ context.Context, action string) (string, error) {
	if s.action != nil {
		return s.action(action), nil
	}
	return `{}`, nil
}

func (s *stubSpider) IsVideoFormat(_ context.Context, rawURL string) (bool, error) {
	return rawURL != "", nil
}

func (s *stubSpider) ManualVideoCheck(context.Context) (bool, error) { return false, nil }

func (s *stubSpider) ProxyURL(context.Context) string { return "" }

func (s *stubSpider) Close() error {
	s.closed = true
	return nil
}

// ptrValue renders an optional int for test failure messages.
func ptrValue(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}
