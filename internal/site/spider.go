package site

import (
	"context"

	"tv-windows/internal/model"
	"tv-windows/internal/rules"
	"tv-windows/internal/spider"
)

// withSpider runs fn against the site's spider instance.
func (a *API) withSpider(ctx context.Context, s *model.Site, fn func(spider.Spider) (string, error)) (string, error) {
	if a.Spiders == nil {
		// Without a runtime loader the honest answer is the one the
		// source's own api string implies.
		return "", spider.Unsupported(s.API)
	}
	sp, err := a.Spiders.Get(ctx, s)
	if err != nil {
		return "", err
	}
	defer sp.Close()
	return fn(sp)
}

// spiderOrCall prefers the spider when the site has one and falls back to a
// plain HTTP call. Player content is the only flow where both shapes exist:
// a type 3 source answers through its spider, a type 4 source through its
// ext URL.
func (a *API) spiderOrCall(ctx context.Context, s *model.Site, viaSpider func(spider.Spider) (string, error), viaHTTP func() (string, error)) (string, error) {
	if s.Type == 3 {
		return a.withSpider(ctx, s, viaSpider)
	}
	return viaHTTP()
}

// isVideoFormat asks the source first, then the rule set.
//
// Java: SiteApi.loadPlayerContent calls Sniffer.isVideoFormat for CMS sites;
// a spider may override it with its own isVideoFormat.
func (a *API) isVideoFormat(s *model.Site, rawURL string) bool {
	if a.Rules != nil {
		return a.Rules.IsVideoFormat(rawURL)
	}
	return rules.IsVideoFormat(rawURL)
}
