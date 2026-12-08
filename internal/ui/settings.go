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
		ui.Text(c, "填入 TVBox 接口地址，或一个本地 json 文件的路径。").
			FontSize(12).TextColor(theme.TextMuted)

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

		ui.Text(c, "加载后会自动记住这个地址，下次启动直接使用。").
			FontSize(12).TextColor(theme.TextMuted)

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

		ui.Box(c).FillWidth().Height(1).Background(theme.Border)
		ui.Text(c, "说明").FontSize(14).Bold()
		ui.Column(c).Gap(4).Children(func() {
			notes := []string{
				"本程序不带任何源：站点、解析、直播全部来自你导入的订阅。",
				"支持与 TVBox / 唐门 相同格式的 JSON 订阅：sites、parses、lives、rules、headers。",
				"JavaScript 源（.js 或 扩展名不是 csp_ 的第三方源）由内置引擎执行。",
				"csp_ 开头的 DEX 源与 node: 源需要 Android 运行时，本程序不执行，会标注跳过的原因。",
				"直播源支持 m3u / txt 列表，以及 JSON 直播接口。",
			}
			for _, note := range notes {
				ui.Text(c, "· "+note).FontSize(12).TextColor(theme.TextMuted)
			}
		})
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
