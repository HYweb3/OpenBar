package main

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/trading"
)

type tradingAPI interface {
	Balances(context.Context) ([]trading.Balance, error)
	Orders(context.Context, string, bool) ([]trading.Order, error)
	Positions(context.Context, string) ([]trading.Position, error)
	AccountLeverages(context.Context, string) ([]trading.LeverageSetting, error)
	PositionMode(context.Context) (string, error)
	Place(context.Context, trading.OrderRequest) (trading.Order, error)
	Cancel(context.Context, trading.Order) error
	Close(context.Context, trading.Position) (trading.Order, error)
	Protect(context.Context, trading.Position, string, string) ([]trading.Order, error)
}

type tradingIdentity struct {
	Config  trading.Config
	Symbol  string
	History bool
}

type tradeAction struct {
	Kind     string
	Identity tradingIdentity
	Request  trading.OrderRequest
	Order    trading.Order
	Position trading.Position
	SL, TP   string
}

type tradingState struct {
	Open, Enabled, Busy                                               bool
	Config                                                            trading.Config
	Profiles                                                          []trading.Config
	Symbol, Tab                                                       string
	History                                                           bool
	Side, Kind, Amount, Price, MarginMode, PositionSide, QuantityUnit string
	SL, TP                                                            string
	Balances                                                          []trading.Balance
	Orders                                                            []trading.Order
	Positions                                                         []trading.Position
	BalanceDone, OrderDone, PositionDone                              bool
	BalanceErr, OrderErr, PositionErr, Message                        string
	Pending                                                           *tradeAction
	identity                                                          tradingIdentity
	resultIdentity                                                    tradingIdentity
	gen                                                               int
	operation                                                         string
	stop                                                              context.CancelFunc
	makeClient                                                        func(trading.Config, *http.Client) (tradingAPI, error)
}

func (s *tradingState) currentIdentity() tradingIdentity {
	return tradingIdentity{s.Config, strings.TrimSpace(s.Symbol), s.History}
}

func tradingAccountMode(cfg trading.Config) string {
	if cfg.Exchange != trading.Bitget {
		return ""
	}
	if cfg.AccountMode == "unified" {
		return "unified"
	}
	return "classic"
}

func sameTradingProfile(a, b trading.Config) bool {
	return a.Exchange == b.Exchange && a.Market == b.Market && a.Demo == b.Demo && tradingAccountMode(a) == tradingAccountMode(b)
}

func (a *application) stopTrading() {
	s := &a.trading
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	s.gen++
	s.Busy = false
	s.operation = ""
}

func (a *application) clearTradingResults() {
	s := &a.trading
	a.stopTrading()
	s.Balances, s.Orders, s.Positions = nil, nil, nil
	s.BalanceDone, s.OrderDone, s.PositionDone = false, false, false
	s.BalanceErr, s.OrderErr, s.PositionErr, s.Message = "", "", "", ""
	s.Pending = nil
	s.resultIdentity = tradingIdentity{}
}

func (a *application) syncTradingIdentity() {
	s := &a.trading
	id := s.currentIdentity()
	if id != s.identity {
		a.clearTradingResults()
		s.Enabled = false
		s.identity = id
	}
}

func (a *application) tradingPath() string {
	if a.file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.file), "trading", "accounts.json")
}

func (a *application) openTrading() {
	if a.modalOpen() {
		return
	}
	s := &a.trading
	if s.Config.Exchange == "" {
		s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Spot, Demo: true}
		s.Symbol, s.Side, s.Kind = "BTCUSDT", "buy", "market"
		s.MarginMode, s.PositionSide, s.QuantityUnit = "cross", "net", "base"
	}
	s.Open, s.Enabled, s.Tab = true, false, "config"
	a.clearTradingResults()
	if path := a.tradingPath(); path != "" {
		profiles, err := trading.LoadConfigs(path)
		if err != nil {
			s.Message = lang.F("账户配置读取失败：%s", err)
		} else {
			s.Profiles = profiles
			if selected, ok := trading.DefaultConfig(profiles); s.Config.ID == "" && ok {
				a.selectTradingProfile(selected)
			} else {
				for _, p := range profiles {
					if trading.ProfileID(p) == trading.ProfileID(s.Config) {
						s.Config = p
						break
					}
				}
			}
		}
	}
	s.identity = s.currentIdentity()
}

func (a *application) closeTrading() {
	if a.trading.Busy && a.trading.operation == "write" {
		a.trading.Open = true
		a.trading.Message = lang.T("正在等待交易结果，请勿重复提交")
		return
	}
	a.stopTrading()
	a.trading.Open, a.trading.Enabled = false, false
	a.trading.Pending = nil
}

func (a *application) chooseTradingProfile(exchange trading.Exchange, market trading.Market, demo bool) {
	s := &a.trading
	cfg := trading.Config{Exchange: exchange, Market: market, Demo: demo}
	if exchange == trading.Bitget && s.Config.Exchange == trading.Bitget {
		cfg.AccountMode = s.Config.AccountMode
	}
	a.selectTradingProfile(cfg)
}

func (a *application) chooseTradingAccountMode(mode string) {
	s := &a.trading
	a.selectTradingProfile(trading.Config{Exchange: trading.Bitget, Market: s.Config.Market, Demo: s.Config.Demo, AccountMode: mode})
}

func (a *application) selectTradingProfile(cfg trading.Config) {
	s := &a.trading
	for _, p := range s.Profiles {
		if cfg.ID != "" && trading.ProfileID(p) == cfg.ID || cfg.ID == "" && sameTradingProfile(p, cfg) {
			cfg = p
			break
		}
	}
	s.Config = cfg
	if cfg.Exchange == trading.OKX {
		s.Symbol = "BTC-USDT"
		if cfg.Market == trading.Perpetual {
			s.Symbol = "BTC-USDT-SWAP"
		}
	} else {
		s.Symbol = "BTCUSDT"
	}
	s.PositionSide, s.QuantityUnit = "net", "base"
	a.syncTradingIdentity()
}

func (a *application) tradingClient(cfg trading.Config) (tradingAPI, error) {
	if f := a.trading.makeClient; f != nil {
		return f(cfg, a.bin.HTTP)
	}
	return trading.NewClient(cfg, a.bin.HTTP)
}

func (a *application) saveTradingProfile() {
	s := &a.trading
	if _, err := a.tradingClient(s.Config); err != nil {
		s.Message = err.Error()
		return
	}
	cfg := s.Config
	previousID := trading.ProfileID(cfg)
	if cfg.ID == "" {
		for _, saved := range s.Profiles {
			if trading.ProfileID(saved) == previousID {
				cfg.ID = previousID
				break
			}
		}
		if cfg.ID == "" {
			id, err := trading.NewProfileID()
			if err != nil {
				s.Message = err.Error()
				return
			}
			cfg.ID = id
		}
	}
	profiles := append([]trading.Config(nil), s.Profiles...)
	found := false
	for i, p := range profiles {
		if trading.ProfileID(p) == previousID {
			profiles[i], found = cfg, true
		}
	}
	if !found {
		profiles = append(profiles, cfg)
	}
	if path := a.tradingPath(); path != "" {
		if err := trading.SaveConfigs(path, profiles); err != nil {
			s.Message = lang.F("账户配置保存失败：%s", err)
			return
		}
	}
	s.Config, s.Profiles = cfg, profiles
	a.syncTradingIdentity()
	a.realProfilesChanged()
	s.Message = lang.T("账户配置已保存到本机")
}

func (a *application) defaultTradingProfile() (trading.Config, bool) {
	s := &a.trading
	if s.Profiles == nil && a.tradingPath() != "" {
		profiles, err := trading.LoadConfigs(a.tradingPath())
		if err != nil {
			s.Message = lang.F("账户配置读取失败：%s", err)
			return trading.Config{}, false
		}
		s.Profiles = profiles
	}
	cfg, ok := trading.DefaultConfig(s.Profiles)
	if !ok || cfg.Validate() != nil {
		return trading.Config{}, false
	}
	return cfg, true
}

func (a *application) newTradingProfile() {
	s := &a.trading
	if s.Busy {
		return
	}
	id, err := trading.NewProfileID()
	if err != nil {
		s.Message = err.Error()
		return
	}
	a.selectTradingProfile(trading.Config{ID: id, Exchange: s.Config.Exchange, Market: s.Config.Market, AccountMode: s.Config.AccountMode, Demo: s.Config.Demo})
}

func (a *application) setDefaultTradingProfile() {
	s := &a.trading
	if s.Busy {
		return
	}
	id := trading.ProfileID(s.Config)
	profiles := append([]trading.Config(nil), s.Profiles...)
	found := false
	for i := range profiles {
		profiles[i].Default = trading.ProfileID(profiles[i]) == id
		found = found || profiles[i].Default
	}
	if !found {
		s.Message = lang.T("先保存账户，再设为默认交易账户")
		return
	}
	if path := a.tradingPath(); path != "" {
		if err := trading.SaveConfigs(path, profiles); err != nil {
			s.Message = lang.F("账户配置保存失败：%s", err)
			return
		}
	}
	s.Profiles = profiles
	for _, p := range profiles {
		if trading.ProfileID(p) == id {
			s.Config = p
			break
		}
	}
	a.syncTradingIdentity()
	a.realProfilesChanged()
	s.Message = lang.T("默认交易账户已保存，图表真实交易将使用此账户")
}

func tradingProfileLabel(c trading.Config) string {
	name := strings.TrimSpace(c.Name)
	if name == "" {
		name = strings.ToUpper(string(c.Exchange))
		if c.ID != "" {
			id := c.ID
			if len(id) > 6 {
				id = id[len(id)-6:]
			}
			name += " " + id
		}
	}
	env := lang.T("实盘")
	if c.Demo {
		env = lang.T("模拟盘")
	}
	mode := ""
	if c.Exchange == trading.Bitget {
		mode = " · " + lang.T("经典账户（v2）")
		if tradingAccountMode(c) == "unified" {
			mode = " · " + lang.T("UTA 统一账户（v3）")
		}
	}
	return fmt.Sprintf("%s · %s · %s · %s%s", name, c.Exchange, c.Market, env, mode)
}

func (a *application) refreshTrading(kind string) {
	a.syncTradingIdentity()
	s := &a.trading
	if s.Busy {
		return
	}
	id := s.currentIdentity()
	client, err := a.tradingClient(id.Config)
	if err != nil {
		s.Message = err.Error()
		return
	}
	a.stopTrading()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	s.stop, s.Busy = cancel, true
	s.operation = kind
	gen := s.gen
	switch kind {
	case "balances":
		s.Balances, s.BalanceErr, s.BalanceDone = nil, "", false
	case "orders":
		s.Orders, s.OrderErr, s.OrderDone = nil, "", false
	case "positions":
		s.Positions, s.PositionErr, s.PositionDone = nil, "", false
	}
	a.spawn(func() {
		defer cancel()
		var balances []trading.Balance
		var orders []trading.Order
		var positions []trading.Position
		var e error
		switch kind {
		case "balances":
			balances, e = client.Balances(ctx)
		case "orders":
			orders, e = client.Orders(ctx, id.Symbol, id.History)
		case "positions":
			positions, e = client.Positions(ctx, id.Symbol)
		}
		a.post(func() {
			if gen != s.gen || !s.Open || s.currentIdentity() != id {
				return
			}
			s.Busy, s.stop = false, nil
			message := ""
			if e != nil {
				message = e.Error()
			}
			switch kind {
			case "balances":
				s.Balances, s.BalanceErr, s.BalanceDone = balances, message, true
			case "orders":
				s.Orders, s.OrderErr, s.OrderDone = orders, message, true
			case "positions":
				s.Positions, s.PositionErr, s.PositionDone = positions, message, true
			}
			s.resultIdentity = id
		})
	})
}

func (a *application) reviewTrade(action tradeAction) {
	a.syncTradingIdentity()
	s := &a.trading
	if s.Busy || !s.Enabled {
		return
	}
	if action.Kind != "place" && s.resultIdentity != s.currentIdentity() {
		return
	}
	action.Identity = s.currentIdentity()
	s.Pending, s.Message = &action, ""
}

// tradeReviewUI applies the 下单确认 settings to the exchange-API panel's
// actions, submitting at once when that action's confirmation is off.
func (a *application) tradeReviewUI(action tradeAction) {
	a.reviewTrade(action)
	kind, side := action.Kind, ""
	if action.Kind == "place" {
		side = action.Request.Side
	}
	if a.trading.Pending != nil && !a.realConfirmNeeded(kind, side) {
		a.confirmTrade()
	}
}

func (a *application) confirmTrade() {
	s := &a.trading
	p := s.Pending
	if p == nil || s.Busy || !s.Enabled || p.Identity != s.currentIdentity() {
		return
	}
	client, err := a.tradingClient(p.Identity.Config)
	if err != nil {
		s.Message, s.Pending = err.Error(), nil
		return
	}
	action := *p
	a.stopTrading()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	s.stop, s.Busy, s.Pending, s.Message = cancel, true, nil, ""
	s.operation = "write"
	gen := s.gen
	a.spawn(func() {
		defer cancel()
		var result []trading.Order
		var e error
		switch action.Kind {
		case "place":
			var o trading.Order
			o, e = client.Place(ctx, action.Request)
			if o.ID != "" || o.ClientID != "" {
				result = append(result, o)
			}
		case "cancel":
			e = client.Cancel(ctx, action.Order)
		case "close":
			var o trading.Order
			o, e = client.Close(ctx, action.Position)
			if o.ID != "" || o.ClientID != "" {
				result = append(result, o)
			}
		case "protect":
			result, e = client.Protect(ctx, action.Position, action.SL, action.TP)
		}
		a.post(func() {
			if gen != s.gen || s.currentIdentity() != action.Identity {
				return
			}
			s.Busy, s.stop = false, nil
			ids := make([]string, 0, len(result))
			for _, o := range result {
				reference := o.ID
				if o.ClientID != "" {
					reference += " Client ID: " + o.ClientID
				}
				if reference != "" {
					ids = append(ids, strings.TrimSpace(reference))
				}
			}
			if e != nil {
				s.Message = lang.F("操作返回：%s", e)
				if len(ids) > 0 {
					s.Message += " · " + lang.F("已提交订单：%s", strings.Join(ids, ", "))
				}
			} else {
				s.Message = lang.T("操作已提交，请刷新查询最新状态")
				if len(ids) > 0 {
					s.Message += " · " + strings.Join(ids, ", ")
				}
			}
			// A confirmed action invalidates position/order snapshots even when its outcome is unknown.
			s.Orders, s.Positions = nil, nil
			s.OrderDone, s.PositionDone = false, false
			s.resultIdentity = tradingIdentity{}
		})
	})
}

func (a *application) tradingDialog(c *ui.Context, t *ui.Theme, k palette) {
	s := &a.trading
	if !s.Open {
		return
	}
	a.syncTradingIdentity()
	ww, wh := c.Size()
	dialogBase(c.Key("exchange-trading-dialog"), &s.Open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(min(900, ww-32)).Height(min(720, wh-48)).Radius(10).Background(k.bg).Border(1, k.line).Label(lang.T("交易所 API"))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			dialogHeader(c, t, k, "交易所 API", "关闭交易面板", a.closeTrading)
			ui.Column(c).FillWidth().Shrink(0).Padding(0, 20, 12, 20).Gap(10).Children(func() {
				// Exchange picker as a segmented control with a clear current
				// selection, followed by the active account and environment.
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, lang.T("交易所")).FontSize(12).TextColor(t.TextMuted).Width(80).Shrink(0).SingleLine()
					ui.Row(c).Gap(6).Children(func() {
						for _, exchange := range []trading.Exchange{trading.Binance, trading.OKX, trading.Bitget} {
							ex := exchange
							if tradeSegment(c, t, k, "trade-exchange-"+string(exchange), string(exchange), s.Config.Exchange == ex, s.Busy) {
								a.chooseTradingProfile(ex, s.Config.Market, s.Config.Demo)
							}
						}
					})
					ui.Text(c, tradingProfileLabel(s.Config)).FontWeight(600).Grow(1).MinWidth(0).SingleLine()
					if s.Config.Demo {
						ui.Text(c, lang.T("模拟盘")).FontSize(12).TextColor(k.amber).Background(k.field).Padding(4, 8).Radius(4)
					} else {
						ui.Text(c, lang.T("实盘")).FontSize(12).TextColor(k.down).Background(k.field).Padding(4, 8).Radius(4)
					}
				})
				// Page tabs, again with the selected page highlighted.
				ui.Row(c).FillWidth().Gap(6).Children(func() {
					for _, tab := range []struct{ id, label string }{{"config", "账户配置"}, {"balances", "余额"}, {"orders", "订单"}, {"positions", "持仓"}, {"place", "下单"}} {
						id := tab.id
						if tradeSegment(c, t, k, "trade-tab-"+id, tab.label, s.Tab == id, s.Busy && id != s.Tab) {
							s.Tab = id
							s.Pending = nil
						}
					}
				})
			})
			ui.Scroll(c.Key("trade-body")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Padding(0, 20, 16, 20).Gap(10).Children(func() {
					if s.Pending != nil {
						a.tradeConfirmation(c, t, k)
						return
					}
					switch s.Tab {
					case "config":
						a.tradeConfigView(c, t, k)
					case "place":
						a.tradeOrderView(c, t, k)
					default:
						a.tradeQueryView(c, t, k)
					}
				})
			})
			ui.Column(c.Key("trade-footer")).FillWidth().Shrink(0).Padding(10, 20).Gap(4).Background(k.field).Children(func() {
				if s.Busy {
					ui.Text(c, lang.T("正在请求交易所…")).FontSize(12)
				}
				if s.Message != "" {
					ui.Text(c, s.Message).FontSize(12).MaxWidth(820)
				}
				ui.Checkbox(c.Key("trade-enable"), &s.Enabled, lang.T("本次会话启用交易")).Disabled(s.Busy)
			})
		})
	})
	if !s.Open {
		a.closeTrading()
	}
	a.syncTradingIdentity()
}

// tradeSegment is one option of a segmented control: the chosen item is
// highlighted, the rest stay quiet. It keeps the same label so tests and
// screen readers see the option text regardless of selection state.
func tradeSegment(c *ui.Context, t *ui.Theme, k palette, key, label string, chosen, off bool) bool {
	b := ui.ButtonBase(c.Key(key)).Height(30).PaddingX(13).Shrink(0).Center().Radius(6).Label(lang.T(label))
	ink := t.Text
	switch {
	case off:
		b.Disabled(true)
		ink = t.TextMuted.Alpha(0.5)
	case chosen:
		b.Background(k.chosen).Border(1, k.accent.Alpha(0.6))
		ink = k.accent
	case b.Hovered():
		b.Background(k.hover).Border(1, k.line)
	default:
		b.Background(k.field).Border(1, k.line)
	}
	if !off {
		b.Cursor(ui.CursorPointer)
	}
	return b.Children(func() {
		fixedText(c, ui.Span{Text: lang.T(label), Size: 12.5, Weight: 600, Color: ink})
	}).Clicked() && !off
}

// tradeSection titles a group of related settings, so the account form reads
// as a few clear steps instead of a flat list of inputs.
func tradeSection(c *ui.Context, t *ui.Theme, k palette, title, hint string, body func()) {
	ui.Column(c).FillWidth().Padding(12, 14).Gap(9).Background(k.hover).Border(1, k.line).Radius(8).Children(func() {
		ui.Text(c, lang.T(title)).FontSize(12).FontWeight(700).TextColor(k.accent)
		if hint != "" {
			ui.Text(c, lang.T(hint)).FontSize(11.5).TextColor(t.TextMuted)
		}
		body()
	})
}

func tradeInput(c *ui.Context, k palette, key, label string, value *string, password, readOnly bool) {
	ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, lang.T(label)).Width(140).Shrink(0).FontSize(12)
		in := ui.TextInput(c.Key(key), value).Grow(1).MinWidth(0).Height(32).FontSize(13).Background(k.field).Label(lang.T(label)).ReadOnly(readOnly)
		if password {
			in.Password()
		}
	})
}

func (a *application) tradeConfigView(c *ui.Context, t *ui.Theme, k palette) {
	s := &a.trading
	ui.Column(c).FillWidth().Gap(18).Children(func() {
		// 1. Pick or create an account.
		tradeSection(c, t, k, "已保存的交易账户", "选择一个账户进行编辑；图表真实交易使用默认账户。", func() {
			chosen, hasDefault := trading.DefaultConfig(s.Profiles)
			if len(s.Profiles) == 0 {
				ui.Text(c, lang.T("还没有账户，点下面的「新增 API 账户」开始。")).FontSize(12).TextColor(t.TextMuted)
			}
			for _, profile := range s.Profiles {
				p := profile
				label := tradingProfileLabel(p)
				isDefault := hasDefault && trading.ProfileID(p) == trading.ProfileID(chosen)
				if isDefault {
					label += " · " + lang.T("默认账户")
				}
				if tradeSegment(c, t, k, "trade-profile-"+trading.ProfileID(p), label,
					trading.ProfileID(p) == trading.ProfileID(s.Config), s.Busy) {
					a.selectTradingProfile(p)
				}
			}
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c.Key("trade-new-profile"), lang.T("新增 API 账户")).Disabled(s.Busy).Clicked() {
					a.newTradingProfile()
				}
				if ui.Button(c.Key("trade-default-profile"), lang.T("设为默认交易账户")).Disabled(s.Busy).Clicked() {
					a.setDefaultTradingProfile()
				}
			})
			if len(s.Profiles) > 1 && !hasDefault {
				ui.Text(c, lang.T("已配置多个账户，请选择一个默认账户用于图表真实交易")).FontSize(12).TextColor(k.accent)
			}
		})

		// 2. Account parameters: name, market, environment and Bitget mode.
		tradeSection(c, t, k, "账户参数", "市场与环境须与交易所实际账户一致。", func() {
			tradeInput(c, k, "trade-profile-name", "账户名称", &s.Config.Name, false, s.Busy)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, lang.T("市场")).FontSize(12).TextColor(t.TextMuted).Width(80).Shrink(0).SingleLine()
				for _, m := range []struct {
					market trading.Market
					label  string
				}{{trading.Spot, "现货"}, {trading.Perpetual, "USDT 永续"}} {
					mk := m.market
					if tradeSegment(c, t, k, "trade-market-"+string(mk), m.label, s.Config.Market == mk, s.Busy) {
						a.chooseTradingProfile(s.Config.Exchange, mk, s.Config.Demo)
					}
				}
			})
			if s.Config.Exchange == trading.Bitget {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, lang.T("账户类型")).FontSize(12).TextColor(t.TextMuted).Width(80).Shrink(0).SingleLine()
					for _, account := range []struct{ mode, label string }{{"classic", "经典账户（v2）"}, {"unified", "UTA 统一账户（v3）"}} {
						mode := account.mode
						if tradeSegment(c, t, k, "trade-account-mode-"+mode, account.label, tradingAccountMode(s.Config) == mode, s.Busy) {
							a.chooseTradingAccountMode(mode)
						}
					}
				})
				ui.Text(c, lang.T("选择与 Bitget API Key 所属账户一致的账户类型，两类账户的密钥分别保存。")).FontSize(12).TextColor(t.TextMuted)
			}
			demo := s.Config.Demo
			if ui.Checkbox(c.Key("trade-demo"), &demo, lang.T("使用模拟盘 API Key")).Disabled(s.Busy).Changed() {
				a.chooseTradingProfile(s.Config.Exchange, s.Config.Market, demo)
			}
		})

		// 3. Credentials and saving.
		tradeSection(c, t, k, "API 密钥", "密钥仅保存在本机独立账户文件，不随图表配置导出或同步。", func() {
			tradeInput(c, k, "trade-api-key", "API Key", &s.Config.APIKey, true, s.Busy)
			tradeInput(c, k, "trade-secret", "API Secret", &s.Config.Secret, true, s.Busy)
			if s.Config.Exchange != trading.Binance {
				tradeInput(c, k, "trade-passphrase", "API Passphrase", &s.Config.Passphrase, true, s.Busy)
			}
			if ui.PrimaryButton(c.Key("trade-save"), lang.T("保存账户配置")).Disabled(s.Busy).Clicked() {
				a.saveTradingProfile()
			}
		})
	})
}

func (a *application) tradeSymbolView(c *ui.Context, t *ui.Theme, k palette) {
	s := &a.trading
	tradeInput(c, k, "trade-symbol", "交易所原生品种代码", &s.Symbol, false, s.Busy)
	example := "BTCUSDT"
	if s.Config.Exchange == trading.OKX {
		example = "BTC-USDT"
		if s.Config.Market == trading.Perpetual {
			example = "BTC-USDT-SWAP"
		}
	}
	ui.Text(c, lang.F("代码示例：%s", example)).FontSize(12).TextColor(t.TextMuted)
}

func (a *application) tradeQueryView(c *ui.Context, t *ui.Theme, k palette) {
	s := &a.trading
	if s.Tab != "balances" {
		a.tradeSymbolView(c, t, k)
	}
	if s.Tab == "orders" {
		ui.Checkbox(c.Key("trade-history"), &s.History, lang.T("查询近期历史订单")).Disabled(s.Busy)
	}
	if ui.Button(c.Key("trade-refresh"), lang.T("刷新查询")).Disabled(s.Busy).Clicked() {
		kind := s.Tab
		a.afterBuild(func() { a.refreshTrading(kind) })
	}
	if s.Tab == "balances" {
		if s.BalanceErr != "" {
			ui.Text(c, lang.F("查询不完整：%s", s.BalanceErr)).TextColor(k.down)
			if len(s.Balances) == 0 {
				return
			}
		}
		if !s.BalanceDone {
			ui.Text(c, lang.T("点击刷新查询账户数据"))
			return
		}
		if len(s.Balances) == 0 {
			ui.Text(c, lang.T("没有非零余额"))
		}
		for _, b := range s.Balances {
			ui.Text(c, lang.F("%s · 可用 %s · 冻结 %s · 总额 %s", b.Asset, b.Free, b.Locked, b.Total)).FontSize(13)
		}
		return
	}
	if s.Tab == "orders" {
		if s.OrderErr != "" {
			ui.Text(c, lang.F("查询不完整：%s", s.OrderErr)).TextColor(k.down)
			if len(s.Orders) == 0 {
				return
			}
		}
		if !s.OrderDone {
			ui.Text(c, lang.T("点击刷新查询账户数据"))
			return
		}
		if len(s.Orders) == 0 {
			ui.Text(c, lang.T("没有订单"))
		}
		for i, o := range s.Orders {
			ui.Column(c.Key("trade-order-" + strconv.Itoa(i))).FillWidth().Padding(10).Gap(6).Background(k.field).Radius(5).Children(func() {
				ui.Text(c, fmt.Sprintf("%s · %s · %s %s · %s", o.ID, o.Symbol, o.Side, o.Type, o.Status)).FontSize(12)
				if o.ClientID != "" {
					ui.Text(c, "Client ID: "+o.ClientID).FontSize(12)
				}
				ui.Text(c, lang.F("数量 %s · 已成交 %s · 价格 %s · 触发价 %s", o.Amount, o.Filled, o.Price, o.TriggerPrice)).FontSize(12)
				if o.Algo {
					ui.Text(c, lang.T("条件订单")).FontSize(11)
				}
				if !s.History && ui.Button(c.Key("trade-cancel-"+strconv.Itoa(i)), lang.T("撤单")).Disabled(!s.Enabled || s.Busy).Clicked() {
					a.tradeReviewUI(tradeAction{Kind: "cancel", Order: o})
				}
			})
		}
		return
	}
	if s.Config.Market == trading.Spot {
		ui.Text(c, lang.T("现货资产请在余额中查看"))
		return
	}
	if s.PositionErr != "" {
		ui.Text(c, lang.F("查询不完整：%s", s.PositionErr)).TextColor(k.down)
		if len(s.Positions) == 0 {
			return
		}
	}
	if !s.PositionDone {
		ui.Text(c, lang.T("点击刷新查询账户数据"))
		return
	}
	if len(s.Positions) == 0 {
		ui.Text(c, lang.T("没有持仓"))
		return
	}
	tradeInput(c, k, "trade-stop-loss", "止损触发价", &s.SL, false, s.Busy)
	tradeInput(c, k, "trade-take-profit", "止盈触发价", &s.TP, false, s.Busy)
	ui.Text(c, lang.T("止盈止损独立提交，部分成功时请按返回的订单号核对。重复设置会新增条件单。")).FontSize(12).TextColor(t.TextMuted)
	for i, p := range s.Positions {
		ui.Column(c.Key("trade-position-" + strconv.Itoa(i))).FillWidth().Padding(10).Gap(6).Background(k.field).Radius(5).Children(func() {
			ui.Text(c, fmt.Sprintf("%s · %s · %s · %s", p.Symbol, p.Side, p.Amount, p.MarginMode)).FontSize(13)
			ui.Text(c, lang.F("开仓价 %s · 标记价 %s · 未实现盈亏 %s", p.EntryPrice, p.MarkPrice, p.UnrealizedPnL)).FontSize(12)
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c.Key("trade-close-"+strconv.Itoa(i)), lang.T("平仓")).Disabled(!s.Enabled || s.Busy).Clicked() {
					a.tradeReviewUI(tradeAction{Kind: "close", Position: p})
				}
				if ui.Button(c.Key("trade-protect-"+strconv.Itoa(i)), lang.T("设置止盈止损")).Disabled(!s.Enabled || s.Busy || (strings.TrimSpace(s.SL) == "" && strings.TrimSpace(s.TP) == "")).Clicked() {
					a.tradeReviewUI(tradeAction{Kind: "protect", Position: p, SL: s.SL, TP: s.TP})
				}
			})
		})
	}
}

func (a *application) tradeOrderView(c *ui.Context, t *ui.Theme, k palette) {
	s := &a.trading
	a.tradeSymbolView(c, t, k)
	ui.Row(c).Gap(8).Children(func() {
		for _, item := range []struct{ id, label string }{{"buy", "买入"}, {"sell", "卖出"}} {
			if ui.Button(c.Key("trade-side-"+item.id), lang.T(item.label)).Disabled(s.Busy).Clicked() {
				s.Side = item.id
			}
		}
		for _, item := range []struct{ id, label string }{{"market", "市价"}, {"limit", "限价"}} {
			if ui.Button(c.Key("trade-type-"+item.id), lang.T(item.label)).Disabled(s.Busy).Clicked() {
				s.Kind = item.id
			}
		}
		ui.Text(c, s.Side+" / "+s.Kind).FontSize(12)
	})
	tradeInput(c, k, "trade-amount", "委托数量", &s.Amount, false, s.Busy)
	if s.Kind == "limit" {
		tradeInput(c, k, "trade-price", "委托价格", &s.Price, false, s.Busy)
	}
	if s.Config.Market == trading.Spot && s.Kind == "market" && s.Side == "buy" {
		ui.Row(c).Gap(8).Children(func() {
			for _, v := range []struct{ id, label string }{{"base", "按基础币数量"}, {"quote", "按计价币金额"}} {
				if ui.Button(c.Key("trade-unit-"+v.id), lang.T(v.label)).Disabled(s.Busy).Clicked() {
					s.QuantityUnit = v.id
				}
			}
			ui.Text(c, s.QuantityUnit).FontSize(12)
		})
		if s.Config.Exchange == trading.Bitget {
			ui.Text(c, lang.T("Bitget 现货市价买入须选择按计价币金额。")).FontSize(12)
		}
	} else if s.Config.Market == trading.Perpetual {
		ui.Row(c).Gap(8).Children(func() {
			for _, mode := range []string{"cross", "isolated"} {
				if ui.Button(c.Key("trade-margin-"+mode), mode).Disabled(s.Busy).Clicked() {
					s.MarginMode = mode
				}
			}
			ui.Text(c, s.MarginMode).FontSize(12)
		})
		ui.Text(c, lang.T("保证金及持仓模式须与交易所账户设置一致；此处不会修改账户模式。")).FontSize(12).TextColor(t.TextMuted)
		ui.Row(c).Gap(8).Children(func() {
			for _, side := range []string{"net", "long", "short"} {
				if ui.Button(c.Key("trade-position-side-"+side), side).Disabled(s.Busy).Clicked() {
					s.PositionSide = side
				}
			}
			ui.Text(c, s.PositionSide).FontSize(12)
		})
		if s.Config.Exchange == trading.OKX {
			ui.Text(c, lang.T("OKX 永续数量单位为张，其他交易所为基础币数量。")).FontSize(12)
		}
	}
	if ui.PrimaryButton(c.Key("trade-review"), lang.T("核对委托")).Disabled(!s.Enabled || s.Busy).Clicked() {
		r := trading.OrderRequest{Symbol: strings.TrimSpace(s.Symbol), Side: s.Side, Type: s.Kind, Amount: strings.TrimSpace(s.Amount)}
		if s.Config.Market == trading.Perpetual {
			r.MarginMode, r.PositionSide = s.MarginMode, s.PositionSide
		}
		if s.Kind == "limit" {
			r.Price = strings.TrimSpace(s.Price)
		}
		if s.Config.Market == trading.Spot && s.Kind == "market" && s.Side == "buy" {
			r.QuantityUnit = s.QuantityUnit
		}
		a.tradeReviewUI(tradeAction{Kind: "place", Request: r})
	}
}

func (a *application) tradeConfirmation(c *ui.Context, t *ui.Theme, k palette) {
	s := &a.trading
	p := s.Pending
	ui.Text(c, lang.T("核对交易操作")).FontSize(17).FontWeight(600)
	environment := lang.T("实盘")
	if p.Identity.Config.Demo {
		environment = lang.T("模拟盘")
	}
	ui.Text(c, fmt.Sprintf("%s · %s · %s", p.Identity.Config.Exchange, p.Identity.Config.Market, environment)).FontSize(14)
	ui.Text(c, lang.F("交易账户：%s", tradingProfileLabel(p.Identity.Config))).FontSize(13)
	if p.Identity.Config.Exchange == trading.Bitget {
		ui.Text(c, lang.F("账户类型：%s", tradingAccountMode(p.Identity.Config))).FontSize(13)
	}
	switch p.Kind {
	case "place":
		r := p.Request
		unit := lang.T("按基础币数量")
		if r.QuantityUnit == "quote" {
			unit = lang.T("按计价币金额")
		}
		if p.Identity.Config.Market == trading.Perpetual && p.Identity.Config.Exchange == trading.OKX {
			unit = lang.T("合约张数")
		}
		ui.Text(c, fmt.Sprintf("%s · %s %s · %s · %s", r.Symbol, r.Side, r.Type, r.Amount, unit)).FontSize(14)
		ui.Text(c, lang.F("价格 %s · 仓位方向 %s · 保证金模式 %s", r.Price, r.PositionSide, r.MarginMode)).FontSize(13)
	case "cancel":
		ui.Text(c, lang.F("撤销订单 %s · %s", p.Order.ID, p.Order.Symbol)).FontSize(14)
	case "close":
		ui.Text(c, lang.F("市价平仓 %s · %s · 数量 %s", p.Position.Symbol, p.Position.Side, p.Position.Amount)).FontSize(14)
	case "protect":
		ui.Text(c, lang.F("保护持仓 %s · %s · 数量 %s", p.Position.Symbol, p.Position.Side, p.Position.Amount)).FontSize(14)
		ui.Text(c, lang.F("止损 %s · 止盈 %s", p.SL, p.TP)).FontSize(14)
	}
	ui.Text(c, lang.T("提交后不会自动重试；网络超时后请先查询订单状态。")).FontSize(12).TextColor(t.TextMuted)
	ui.Row(c).Gap(10).Children(func() {
		if ui.PrimaryButton(c.Key("trade-confirm"), lang.T("确认提交交易")).Disabled(!s.Enabled || s.Busy).Clicked() {
			a.confirmTrade()
		}
		if ui.Button(c.Key("trade-abandon"), lang.T("返回修改")).Clicked() {
			s.Pending = nil
		}
	})
}
