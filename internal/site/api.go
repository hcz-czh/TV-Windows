// Package site implements the five source flows every VOD site goes through:
// home, category, detail, player and search.
//
// This is the heart of the protocol. Whatever the site type — Apple CMS XML,
// JSON web API, plain page, or JS spider — the caller always gets the same
// model.Result back.
//
// Java: app/src/main/java/com/fongmi/android/tv/api/SiteApi.java
package site

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"tv-windows/internal/model"
	"tv-windows/internal/net"
	"tv-windows/internal/rules"
	"tv-windows/internal/spider"
	"tv-windows/internal/trans"
)

// LocalKey is the pseudo site that plays a local file.
// Java: SiteApi.LOCAL.
const LocalKey = "local_file"

// PushKey is the pseudo site that plays a pushed address.
// Java: SiteApi.PUSH.
const PushKey = "push_agent"

// extendThreshold is the documented fact that a site's ext is sent as query
// parameters up to 1000 characters and as a form body beyond that.
// Java: SiteApi.newCall.
const extendThreshold = 1000

// urlScheme matches a pic that already carries a scheme.
var urlScheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

// picHeaders finds the trailer a pic uses to carry request headers.
var picHeaders = regexp.MustCompile(`@(?:Headers|Cookie|Referer|User-Agent)=`)

// ErrNoSite reports a key that is not in the subscription.
var ErrNoSite = errors.New("site: unknown site key")

// API runs source requests.
type API struct {
	// HTTP performs the type 0/1/2/4 requests.
	HTTP *net.Client
	// Spiders resolves type 3 sources.
	Spiders *spider.Loader
	// Rules is the subscription's rule set, applied when sniffing.
	Rules *rules.Set
	// Flags is the subscription's global vip flags, handed to
	// playerContent.
	Flags []string
	// WebName is the display name of the built-in page player.
	WebName string
}

// CategoryRequest is one category page request.
type CategoryRequest struct {
	// TID is the category id.
	TID string
	// Page is the page number, as the protocol sends it (a string).
	Page string
	// Filter is the user's filter selection. It is sent as "f" for type 1
	// and as a base64 "ext" for type 4.
	Filter map[string]string
	// Extend is the user's filter selection as the category carries it; it
	// is the map the UI keeps per category. Sent as-is for type 3.
	Extend map[string]string
	// FilterEnabled mirrors the "filter" flag the protocol passes through.
	FilterEnabled bool
}

// DetailRequest is one detail request.
type DetailRequest struct {
	// ID is the video id. For the push pseudo site it may carry a
	// "push://" prefix.
	ID string
	// Builtin asks the push pseudo site to bypass the source and play the
	// id directly.
	Builtin bool
}

// PlayerRequest is one player request.
type PlayerRequest struct {
	Flag string
	ID   string
	// Builtin behaves as in DetailRequest.
	Builtin bool
	// QualityPosition picks a target when the source returns several; a
	// negative value leaves the source's own choice.
	QualityPosition int
}

// Player returns the playable target for one episode.
func (a *API) Player(ctx context.Context, s *model.Site, req PlayerRequest) (*model.Result, error) {
	result, err := a.loadPlayer(ctx, s, req)
	if err != nil {
		return nil, err
	}
	if req.QualityPosition >= 0 && result.URL.Len() > 0 {
		result.URL.Set(req.QualityPosition)
	}
	if result.URL.IsEmpty() {
		return nil, errors.New("site: no playable url")
	}
	return result, nil
}

// loadPlayer mirrors Java's SiteApi.loadPlayerContent: it asks the source for
// a target but does not validate it.
func (a *API) loadPlayer(ctx context.Context, s *model.Site, req PlayerRequest) (*model.Result, error) {
	id := originalID(req.ID)
	if s == nil {
		return nil, ErrNoSite
	}
	if s.Key == PushKey && req.Builtin {
		return a.directPlayer(s.Key, req.Flag, id), nil
	}
	switch s.Type {
	case 3, 4:
		body, err := a.spiderOrCall(ctx, s, func(sp spider.Spider) (string, error) {
			return sp.PlayerContent(ctx, req.Flag, id, a.Flags)
		}, func() (string, error) {
			return a.call(ctx, s, url.Values{"play": {id}, "flag": {req.Flag}}, "")
		})
		if err != nil {
			return nil, err
		}
		result, err := model.DecodeJSON([]byte(body))
		if err != nil {
			return nil, err
		}
		if vod := result.FirstVod(); vod != nil {
			vod.Prepare()
		}
		if result.Flag == "" {
			result.Flag = req.Flag
		}
		result.Header = s.Header
		result.Key = s.Key
		return result, nil
	case 0, 1, 2:
		result := &model.Result{
			URL:     model.NewURL(id),
			Key:     s.Key,
			Flag:    req.Flag,
			Header:  s.Header,
			PlayURL: s.PlayURL,
		}
		parse := 0
		if s.PlayURL != "" || !a.isVideoFormat(s, id) {
			parse = 1
		}
		result.Parse = &parse
		return result, nil
	}
	return nil, fmt.Errorf("site: unknown site type %d", s.Type)
}

// Detail returns the full record for one video.
func (a *API) Detail(ctx context.Context, s *model.Site, req DetailRequest) (*model.Result, error) {
	original := req.ID
	isPush := s != nil && s.Key == PushKey && isPushURL(req.ID)
	id := req.ID
	if isPush {
		id = strings.TrimPrefix(id, "push://")
	}
	if s == nil {
		return nil, ErrNoSite
	}
	if s.Key == LocalKey {
		return a.directDetail(original, id, "", false), nil
	}
	if s.Key == PushKey && !isPush {
		// Every push address is split into one episode per line.
		// Java: SiteApi.detailContent returns directDetail(..., R.string.push)
		// for the push key in both the builtin and the empty-site case.
		return a.directDetail(original, id, id, true), nil
	}

	var body string
	var err error
	if s.Type == 3 {
		body, err = a.withSpider(ctx, s, func(sp spider.Spider) (string, error) {
			return sp.DetailContent(ctx, []string{id})
		})
	} else {
		body, err = a.call(ctx, s, url.Values{"ac": {ac(s.Type)}, "ids": {id}}, "")
	}
	if err != nil {
		return nil, err
	}
	result, err := model.Decode(s.Type, []byte(body))
	if err != nil {
		return nil, err
	}
	a.parseResult(s, nil, result)
	if isPush {
		if vod := result.FirstVod(); vod != nil {
			vod.ID = original
		}
	}
	if vod := result.FirstVod(); vod != nil {
		vod.Prepare()
	}
	return result, nil
}

// Home returns the source's首页: its categories and its picks.
func (a *API) Home(ctx context.Context, s *model.Site) (*model.Result, error) {
	if s == nil {
		return nil, ErrNoSite
	}
	var result *model.Result
	switch s.Type {
	case 3:
		home, err := a.withSpider(ctx, s, func(sp spider.Spider) (string, error) {
			return sp.HomeContent(ctx, true)
		})
		if err != nil {
			return nil, err
		}
		video, err := a.withSpider(ctx, s, func(sp spider.Spider) (string, error) {
			return sp.HomeVideoContent(ctx)
		})
		if err != nil {
			video = ""
		}
		result, err = model.DecodeJSON([]byte(home))
		if err != nil {
			return nil, err
		}
		extra, err := model.DecodeJSON([]byte(video))
		if err == nil && len(extra.List) > 0 {
			result.List = extra.List
		}
	case 4:
		ext, err := a.fetchExt(ctx, s)
		if err != nil {
			return nil, err
		}
		body, err := a.callURL(ctx, s, ext, url.Values{"filter": {"true"}})
		if err != nil {
			return nil, err
		}
		result, err = model.DecodeJSON([]byte(body))
		if err != nil {
			return nil, err
		}
	default:
		response, err := a.httpFor(s).Get(ctx, s.API, s.Header)
		if err != nil {
			return nil, err
		}
		result, err = model.Decode(s.Type, response.Body)
		if err != nil {
			return nil, err
		}
		a.parseResult(s, response.URL, result)
		filled, err := a.fetchPic(ctx, s, result)
		if err != nil {
			return nil, err
		}
		result = filled
	}
	a.setTypes(s, result)
	return result, nil
}

// Category returns one page of a category.
func (a *API) Category(ctx context.Context, s *model.Site, req CategoryRequest) (*model.Result, error) {
	if s == nil {
		return nil, ErrNoSite
	}
	extend := req.Extend
	if extend == nil {
		extend = req.Filter
	}
	if s.Type == 3 {
		body, err := a.withSpider(ctx, s, func(sp spider.Spider) (string, error) {
			return sp.CategoryContent(ctx, req.TID, req.Page, req.FilterEnabled, extend)
		})
		if err != nil {
			return nil, err
		}
		result, err := model.DecodeJSON([]byte(body))
		if err != nil {
			return nil, err
		}
		for _, vod := range result.List {
			vod.Site = s
		}
		return result, nil
	}

	params := url.Values{}
	switch s.Type {
	case 1:
		if len(extend) > 0 {
			encoded, err := json.Marshal(extend)
			if err != nil {
				return nil, err
			}
			params.Set("f", string(encoded))
		}
	case 4:
		encoded, err := json.Marshal(extend)
		if err != nil {
			return nil, err
		}
		params.Set("ext", base64URL(encoded))
	}
	params.Set("ac", ac(s.Type))
	params.Set("t", req.TID)
	params.Set("pg", req.Page)

	body, err := a.callValues(ctx, s, params, "")
	if err != nil {
		return nil, err
	}
	result, err := model.Decode(s.Type, []byte(body))
	if err != nil {
		return nil, err
	}
	a.parseResult(s, nil, result)
	for _, vod := range result.List {
		vod.Site = s
	}
	return result, nil
}

// Search queries one site.
func (a *API) Search(ctx context.Context, s *model.Site, keyword string, quick bool, page string) (*model.Result, error) {
	if s == nil {
		return nil, ErrNoSite
	}
	keyword = trans.Convert(keyword, s.Lang)
	hasPage := page != "" && page != "1"

	if s.Type == 3 {
		body, err := a.withSpider(ctx, s, func(sp spider.Spider) (string, error) {
			if hasPage {
				return sp.SearchContent(ctx, keyword, quick, page)
			}
			return sp.SearchContent(ctx, keyword, quick, "")
		})
		if err != nil {
			return nil, err
		}
		result, err := model.DecodeJSON([]byte(body))
		if err != nil {
			return nil, err
		}
		for _, vod := range result.List {
			vod.Site = s
		}
		return result, nil
	}

	params := url.Values{
		"wd":     {keyword},
		"quick":  {boolString(quick)},
		"extend": {""},
	}
	// The first page deliberately omits pg: many CMSs differ here.
	if hasPage {
		params.Set("pg", page)
	}
	body, err := a.callValues(ctx, s, params, "")
	if err != nil {
		return nil, err
	}
	result, err := model.Decode(s.Type, []byte(body))
	if err != nil {
		return nil, err
	}
	a.parseResult(s, nil, result)
	filled, err := a.fetchPic(ctx, s, result)
	if err != nil {
		return nil, err
	}
	for _, vod := range filled.List {
		vod.Site = s
	}
	return filled, nil
}

// Action runs a source-defined action.
func (a *API) Action(ctx context.Context, s *model.Site, action string) (*model.Result, error) {
	if s == nil {
		return nil, ErrNoSite
	}
	switch s.Type {
	case 3:
		body, err := a.withSpider(ctx, s, func(sp spider.Spider) (string, error) {
			return sp.Action(ctx, action)
		})
		if err != nil {
			return nil, err
		}
		return model.DecodeJSON([]byte(body))
	case 4:
		response, err := a.httpFor(s).Get(ctx, action, s.Header)
		if err != nil {
			return nil, err
		}
		return model.DecodeJSON(response.Body)
	default:
		return model.Empty(), nil
	}
}

// call performs a request to the site API with the protocol's GET/POST
// switch on the ext length.
func (a *API) call(ctx context.Context, s *model.Site, params url.Values, extend string) (string, error) {
	return a.callValues(ctx, s, params, extend)
}

func (a *API) callValues(ctx context.Context, s *model.Site, params url.Values, extend string) (string, error) {
	if extend == "" {
		extend = s.Ext
	}
	if extend != "" {
		params.Set("extend", extend)
	}
	response, err := a.httpFor(s).Call(ctx, s.API, s.Header, params, len(extend) > extendThreshold)
	if err != nil {
		return "", err
	}
	return response.Text(), nil
}

// callURL is callValues against an explicit URL rather than the site's api.
func (a *API) callURL(ctx context.Context, s *model.Site, rawURL string, params url.Values) (string, error) {
	response, err := a.httpFor(s).Call(ctx, rawURL, s.Header, params, false)
	if err != nil {
		return "", err
	}
	return response.Text(), nil
}

func (a *API) httpFor(s *model.Site) *net.Client {
	client := a.HTTP
	if client == nil {
		client = net.New()
	}
	if s != nil && s.Timeout > 0 {
		return client.WithTimeout(time.Duration(s.Timeout) * time.Second)
	}
	return client
}

// fetchExt resolves a type 4 site's ext when it is a URL, caching nothing:
// the protocol re-fetches on every load.
// Java: Site.fetchExt.
func (a *API) fetchExt(ctx context.Context, s *model.Site) (string, error) {
	if !strings.HasPrefix(s.Ext, "http") {
		return s.Ext, nil
	}
	response, err := a.httpFor(s).Get(ctx, s.Ext, s.Header)
	if err != nil {
		return "", err
	}
	ext := strings.TrimSpace(response.Text())
	if ext == "" {
		return s.Ext, nil
	}
	s.Ext = ext
	return ext, nil
}

// parseResult resolves relative pics for the CMS types.
func (a *API) parseResult(s *model.Site, base *url.URL, result *model.Result) {
	if s == nil || result == nil {
		return
	}
	if s.Type != 0 && s.Type != 1 {
		return
	}
	for _, vod := range result.List {
		resolvePic(base, vod)
	}
}

// resolvePic turns a relative pic into an absolute one, keeping any
// "@Headers=…" trailer intact.
func resolvePic(base *url.URL, vod *model.Vod) {
	pic := strings.TrimSpace(vod.Pic)
	if pic == "" || urlScheme.MatchString(pic) {
		return
	}
	head, trailer := pic, ""
	if loc := picHeaders.FindStringIndex(pic); loc != nil {
		head, trailer = pic[:loc[0]], pic[loc[0]:]
	}
	if head == "" || base == nil {
		return
	}
	resolved, err := url.Parse(head)
	if err != nil {
		return
	}
	vod.Pic = base.ResolveReference(resolved).String() + trailer
}

// fetchPic batch-fetches pics when the list came back without them.
// Java: SiteApi.fetchPic.
func (a *API) fetchPic(ctx context.Context, s *model.Site, result *model.Result) (*model.Result, error) {
	if s.Type > 2 || len(result.List) == 0 {
		return result, nil
	}
	if vod := result.FirstVod(); vod != nil && vod.Pic != "" {
		return result, nil
	}
	categories := s.Categories
	ids := make([]string, 0, len(result.List))
	for _, vod := range result.List {
		if len(categories) == 0 || containsString(categories, vod.Type) {
			ids = append(ids, vod.ID)
		}
	}
	if len(ids) == 0 {
		result.List = nil
		return result, nil
	}
	response, err := a.httpFor(s).Call(ctx, s.API, s.Header, url.Values{
		"ac":  {ac(s.Type)},
		"ids": {strings.Join(ids, ",")},
	}, false)
	if err != nil {
		return nil, err
	}
	filled, err := model.Decode(s.Type, response.Body)
	if err != nil {
		return nil, err
	}
	a.parseResult(s, response.URL, filled)
	if len(filled.List) == 0 {
		result.List = nil
		return result, nil
	}
	result.List = filled.List
	return result, nil
}

// setTypes merges the filter map into the category list and applies the
// site's category allow-list.
// Java: SiteApi.setTypes.
func (a *API) setTypes(s *model.Site, result *model.Result) {
	if result == nil {
		return
	}
	if len(result.Filters) > 0 {
		for _, class := range result.Types {
			if filters, ok := result.Filters[class.TypeID]; ok {
				class.Filters = filters
			}
		}
	}
	if len(s.Categories) == 0 {
		return
	}
	byName := make(map[string]*model.Class, len(result.Types))
	for _, class := range result.Types {
		byName[class.TypeName] = class
	}
	kept := make([]*model.Class, 0, len(s.Categories))
	for _, name := range s.Categories {
		if class, ok := byName[name]; ok {
			kept = append(kept, class)
		}
	}
	if len(kept) > 0 {
		result.Types = kept
	}
}

// directDetail builds a detail record from a raw address, used by the push
// and local pseudo sites.
// Java: SiteApi.directDetail.
func (a *API) directDetail(id, target, name string, push bool) *model.Result {
	vod := &model.Vod{ID: id, Name: name}
	flag := model.NewFlag(pushLabel(push))
	lines := []string{target}
	if push {
		lines = splitLines(target)
	}
	for _, line := range lines {
		addDirectEpisode(flag, line, push)
	}
	vod.Flags = append(vod.Flags, flag)
	vod.Prepare()
	return &model.Result{List: []*model.Vod{vod}}
}

// directPlayer builds a player result from a raw address.
// Java: SiteApi.directPlayer.
func (a *API) directPlayer(key, flag, id string) *model.Result {
	parse := 0
	if key == PushKey && isWebPage(id) {
		parse = 1
	}
	return &model.Result{
		URL:   model.NewURL(id),
		Key:   key,
		Flag:  flag,
		Parse: &parse,
	}
}

// addDirectEpisode appends one line of a pushed address list.
// Java: SiteApi.addDirectEpisode.
func addDirectEpisode(flag *model.Flag, line string, push bool) {
	address := strings.TrimSpace(line)
	if address == "" {
		return
	}
	number := fmt.Sprintf("%02d", len(flag.Episodes)+1)
	if push && isNamedLine(address) {
		if i := strings.IndexByte(address, '$'); i >= 0 {
			title := strings.TrimSpace(address[:i])
			if title == "" {
				title = number
			}
			flag.Episodes = append(flag.Episodes, model.NewEpisode(title, "", strings.TrimSpace(address[i+1:])))
			return
		}
	}
	flag.Episodes = append(flag.Episodes, model.NewEpisode(number, "", address))
}

// isNamedLine decides whether "title$url" is really named, rather than a
// plain address that happens to contain a dollar sign.
// Java: SiteApi.isNamedLine.
func isNamedLine(raw string) bool {
	delimiter := strings.IndexByte(raw, '$')
	if delimiter < 0 {
		return false
	}
	colon := strings.IndexByte(raw, ':')
	if delimiter < colon || colon < 0 {
		return true
	}
	if strings.HasPrefix(raw[colon+1:], "?") {
		return false
	}
	if scheme := strings.Index(raw, "://"); scheme >= 0 {
		return delimiter < scheme
	}
	return false
}

// isWebPage reports whether an address is an HTML page.
// Java: SiteApi.isWebPage.
func isWebPage(raw string) bool {
	path := strings.ToLower(stripQueryAndFragment(raw))
	for _, suffix := range []string{".htm", ".html", ".shtm", ".shtml"} {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

func stripQueryAndFragment(raw string) string {
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		return raw[:i]
	}
	return raw
}

// originalID unwraps a "source://episode?id=…&target=…" selection.
// Java: SourceUrl.original.
func originalID(raw string) string {
	const prefix = "source://episode?"
	if len(raw) < len(prefix) || !strings.EqualFold(raw[:len(prefix)], prefix) {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if id := u.Query().Get("id"); id != "" {
		return id
	}
	return raw
}

// isPushURL reports a "push://" address.
// Java: Source.isPush.
func isPushURL(raw string) bool { return strings.HasPrefix(strings.ToLower(raw), "push://") }

func ac(typ int) string {
	if typ == 0 {
		return "videolist"
	}
	return "detail"
}

func pushLabel(push bool) string {
	if push {
		return "推送"
	}
	return "本地"
}

func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.Split(text, "\n")
}

func boolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// base64URL matches Android's Base64.URL_SAFE | NO_WRAP.
func base64URL(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
