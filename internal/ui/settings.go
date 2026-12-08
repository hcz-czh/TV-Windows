package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// settingsState is what the settings page holds between frames.
type settingsState struct {
	// url is the address being typed, before it is loaded.
	url string
	// ready is true once url was filled from the config.
	ready bool
	// error is the last failure of a save.
	err string
}

// settings draws the subscription editor: the address, the remembered one,
// and a button that loads it.
func (r *Root) settings(c *ui.Context, route *ui.Route) {
	theme := c.Theme()
	state := &r.pages.setting
	if !state.ready {
		state.url = r.app.CurrentSource()
		if state.url == "" {
			state.url = r.rememberedURL()
		}
		state.ready = true
	}

	ui.Column(c).Fill().Padding(28).Gap(16).Children(func() {
		ui.Text(c, "订阅").FontSize(20).Bold()

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c, &state.url).Grow(1).Placeholder("https://…/tvbox.json").
				Submitted()
			loadLabel := "加载"
			if r.app.Loading() {
				loadLabel = "加载中…"
			}
			if ui.PrimaryButton(c, loadLabel).Disabled(r.app.Loading() || strings.TrimSpace(state.url) == "").Clicked() {
				r.loadSubscription(state.url)
			}
		})

		if sub := r.app.Sources(); sub != nil {
			ui.Box(c).FillWidth().Height(1).Background(theme.Border)
			ui.Column(c).Gap(4).Children(func() {
				ui.Text(c, "当前订阅").FontSize(14).Bold()
				facts := []string{
					"站点 " + itoa(len(sub.Sites)),
					"解析 " + itoa(len(sub.Parses)),
					"直播 " + itoa(len(sub.Lives)),
					"规则 " + itoa(len(sub.Rules)),
				}
				ui.Text(c, strings.Join(facts, " · ")).FontSize(12).TextColor(theme.TextMuted)
				ui.Text(c, "来源 "+shorten(sub.URL, 100)).FontSize(12).TextColor(theme.TextMuted).
					Ellipsis(sub.URL)
			})
		}

		if state.err != "" {
			ui.Text(c, state.err).FontSize(12).TextColor(theme.Danger)
		}

	})
}

// loadSubscription remembers and loads an address.
func (r *Root) loadSubscription(rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	r.pages.setting.err = ""
	// The address is remembered before the fetch: a subscription that fails
	// to load should not disappear from the box when the app restarts.
	if err := r.saveURL(rawURL); err != nil {
		r.pages.setting.err = "保存地址失败：" + err.Error()
	}
	r.toastf("正在加载 %s", shorten(rawURL, 60))
	r.app.Load(rawURL)
}

// honestNames keeps a source name that is empty readable.
func honestName(name, fallback string) string {
	cleaned := cleanName(name)
	if cleaned == "" {
		return fallback
	}
	return cleaned
}
