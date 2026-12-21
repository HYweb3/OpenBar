package lang

// Texts of request.security on other markets and of importing scripts from
// a link.
func init() {
	for zh, enText := range map[string]string{
		"request.security 的品种要是文字，如 \"BINANCE:ETHUSDT\"":                                    "request.security's symbol must be text, as \"BINANCE:ETHUSDT\"",
		"request.security 要 %s 的 %s K 线，这里没有能取数据的行情源（如 pinecheck 离线检查），OpenBar 不会拿别的 K 线顶替": "request.security needs %s's %s bars, and there is no data source here (as in pinecheck's offline check): OpenBar will not stand other bars in for them",
		"request.security 取不到 %s 的 %s K 线：%s":                                               "request.security cannot get %s's %s bars: %s",
		"没有 K 线":                "no bars",
		"认不出周期 %s":              "unknown interval %s",
		"%s 没有秒级 K 线":           "%s has no bars of seconds",
		"回放到的时间之前没有这些 K 线":      "none of these bars closed before the replay's time",
		"不能从本机或局域网的地址导入":        "Cannot import from this machine or its local network",
		"从 URL / Gist 导入":       "Import from URL / Gist",
		"从 URL / Gist 导入…":      "Import from URL / Gist…",
		"代码已复制，可以发给别人":          "Code copied, ready to share",
		"关闭导入":                  "Close import",
		"只能导入 http 或 https 链接":  "Only http or https links can be imported",
		"复制代码":                  "Copy code",
		"复制脚本代码":                "Copy script code",
		"已取到「%s」，看过代码后保存":       "Fetched \"%s\": look over the code, then save",
		"脚本超过 1 MB，不像是 Pine 脚本": "Over 1 MB: that is not a Pine script",
		"脚本链接":                  "Script link",
		"获取":                    "Fetch",
		"获取中…":                  "Fetching…",
		"获取脚本":                  "Fetch script",
		"贴上 Pine 脚本的 raw 链接、GitHub 文件链接或 Gist 链接，取到后在编辑器里看过代码再保存。": "Paste a Pine script's raw link, a GitHub file link or a Gist link. It opens in the editor, to look over before saving.",
		"跳转太多次":         "Too many redirects",
		"这个 Gist 里没有文件": "This Gist has no files",
		"这个链接打开的是网页，不是脚本：请用 raw 链接或 Gist 链接": "This link opens a web page, not a script: use a raw link or a Gist link",
		"链接写得不对":         "The link is malformed",
		"链接打不开：%s":       "The link did not open: %s",
		"链接里没有 Gist 的编号": "The link has no Gist ID",
		"链接里的内容不是文字":     "The link's content is not text",
	} {
		en[zh] = enText
	}
}
