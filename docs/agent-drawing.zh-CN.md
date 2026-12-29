# 绘图接口参考

OpenBar 的本地 HTTP API 和 MCP 服务开放界面注册的绘图工具。界面新增绘图工具后，该工具自动出现在接口目录中，也能通过创建接口调用。

在**设置 > 本地接口**启用本地 API。默认地址为 `http://127.0.0.1:19836`。设置页提供 MCP 连接命令。

## 操作

| MCP 工具 | HTTP 接口 | 结果 |
| --- | --- | --- |
| `drawing_tools` | `GET /api/drawing/tools` | 当前工具、锚点、适用样式字段和样式 Schema |
| `drawing_create` | `POST /api/drawing` | 新建画线及其 ID |
| `drawing_list` | `GET /api/drawing` | 筛选后的画线、总数、图表状态和计算读数 |
| `drawing_update` | `PATCH` 或 `PUT /api/drawing` | 按 ID 修改已有画线 |
| `drawing_delete` | `DELETE /api/drawing` | 按 ID 删除已有画线 |
| `drawing_clear` | `POST /api/drawing/clear` | 清空目标品种的画线 |
| `drawing_copy` | `POST /api/drawing/copy` | 按界面的偏移规则复制画线，生成新 ID |
| `drawing_select` | `POST /api/drawing/select` | 选中画线，可同时打开设置 |
| `drawing_reorder` | `POST /api/drawing/reorder` | 调整视觉顺序 |
| `drawing_undo`、`drawing_redo` | `POST /api/drawing/undo`、`POST /api/drawing/redo` | 撤销或重做目标图表的画线修改 |
| `drawing_state` | `POST /api/drawing/state` | 查询或修改全局画线显隐、锁定 |
| `drawing_defaults` | `GET` 或 `POST /api/drawing/defaults` | 查询、设置或重置工具的默认样式 |
| `drawing_measure` | `POST /api/drawing/measure` | 测量两个锚点，不保存画线 |

每个工具也可以通过 `POST /api/tools/{name}` 调用，参数与 MCP 相同。见[大模型接口参考](agent-api.zh-CN.md)。

请求默认作用于活动图表。画线使用正常的图表渲染、持久保存、编辑与撤销。切换周期后，锚点仍然按时间戳对齐。

临时测量尺不保存画线，因此不属于绘图类型。

## 创建请求

HTTP 请求需带 `Content-Type: application/json`。MCP 的 `drawing_create` 接受相同的标准请求字段。

```json
{
	"kind": "trend",
	"points": [
		{"time": 1798243200000, "price": 80000},
		{"time": 1798329600000, "price": 82500}
	],
	"style": {
		"color": "#FF9800",
		"width": 2,
		"style": 1,
		"text": "阻力线",
		"extR": true
	}
}
```

| 字段 | 含义 |
| --- | --- |
| `kind` | `drawing_tools` 返回的工具类型 |
| `points` | 按工具目录给出的顺序排列的锚点 |
| `points[].time` | K 线开盘时间，Unix 毫秒 |
| `points[].price` | 有限的价格数值 |
| `style` | 可选样式，字段由 `styleSchema` 说明 |
| `symbol` | 已打开图表的完整品种名 |
| `chartId` | `chart_list` 返回的主窗口当前标签页图表编号，从 1 开始；`0` 表示该窗口的活动图表 |
| `pane` | 指标副图的指标类型，例如 `rsi` |
| `paneId` | `chart_list` 返回的具体指标实例 ID |

固定锚点工具必须传入注册的锚点数量。画笔和路径接受多个锚点。工具目录说明每种工具的最少锚点数，以及每个锚点需要哪些坐标。

单次请求最多接受 10,000 个锚点和 1 MiB 的 JSON。省略的可选坐标使用最后一根已显示 K 线的时间和收盘价。

水平线需要价格。垂直线和锚定 VWAP 需要时间。大多数其他锚点需要时间和价格。多头与空头盈亏比的锚点依次是入场、止盈、止损和右边界。

`symbol` 优先匹配活动图表，否则匹配唯一已打开图表；有多个匹配时需要指定 `chartId`。同时提供的 `symbol` 和 `chartId` 必须指向同一品种。绘图请求不会切换品种。

省略 `pane` 和 `paneId` 时画在 K 线上。同一种指标有多个副图时使用 `paneId`。盈亏比、锚定 VWAP 和固定范围成交量分布依赖 K 线数据，不能放在指标副图。

## 修改和选择

修改请求使用已有 `id`，并提供 `points`、`style`、`text`、`color`、`pane`、`paneId` 中至少一项。省略的值保持原样，画线保留原 ID 和类型。

`drawing_reorder` 的 `move` 是 `front`、`forward`、`backward` 或 `back`，分别表示置顶、上移、下移、置底。`drawing_select` 接受 `id` 和可选的 `openSettings`，`id: 0` 取消选择。

`drawing_state` 接受可选的 `hidden`、`locked` 布尔值，用于全局开关。单条画线自己的显隐和锁定值保持原样。

## 列表和读数

`drawing_list` 接受 `symbol`、`chartId`、`id`、`kind`、`paneId`、`offset`、`limit`、`detail`。`paneId: 0` 筛选主图画线，`limit: 0` 返回全部匹配项。结果包含分页前的 `total`，以及带有 `canUndo`、`canRedo`、`selectedId`、`hidden`、`locked` 的 `state`。

每条画线返回已保存的 `pane`、`paneId`、完整样式，以及 `effectiveVisible`、`effectiveLocked`、`selected`。实际可见性还考虑全局开关、周期显隐和指标副图是否可用。

支持的画线还返回 `metrics`，包括仓位数量及风险收益金额、锚定 VWAP 和标准差带、成交量分布的 POC／VAH／VAL、区间测量、线条数值和斜率。读数使用已显示 K 线，并遵守回放范围。

锚定 VWAP 默认只返回最新值。`detail: true` 还返回它在每根 K 线上的值（`series`）和成交量分布的分桶（`bins`），数据量很大，建议和 `id` 一起用。

仓位读数包含当前价格及当前盈亏。线条的 `value` 按当前坐标轴在最后一根已显示 K 线处计算，对数轴使用对数插值；`slopePerBar` 和 `slopePerMs` 表示两锚点之间的原始价格变化率，`angleDegrees` 是当前图表中的屏幕角度。

`drawing_measure` 接受两个完整的时间和价格锚点，返回涨跌、百分比、带方向的 K 线数、毫秒时长及包含端点的成交量总和。已保存画线和界面测量尺都保持原样。

## 样式

`styleSchema` 直接来自已保存画线的结构，包含界面的颜色、线宽、线型、文字、填充、延长线、斐波那契档位、仓位计算、显隐与锁定设置。画线 ID、类型和锚点在 `style` 外指定。

省略的样式保留该工具已保存的默认值。显式传入的 `false` 和零值会生效。

| 设置 | 值 |
| --- | --- |
| `color`、`fill`、`textColor` | 十六进制颜色字符串 |
| `style` | `0` 实线，`1` 虚线，`2` 点线 |
| `back`、`mid`、`labels` 等三态设置 | `0` 工具默认，`1` 开启，`2` 关闭 |
| `levels` | `{ "v": 数值, "c": 颜色, "off": 是否关闭 }` 数组 |

完整字段以工具目录返回的当前 Schema 为准。新增的持久样式字段会自动开放。

每个工具还返回 `styleFields`，即它会用到的样式字段。各字段的含义见 `styleSchema`，已保存的默认值用 `drawing_defaults` 查询。

`drawing_defaults` 的 `action` 是 `get`、`set` 或 `reset`。查询时省略 `kind` 可读取全部默认样式；设置时需要 `kind`、`style`；重置会恢复该工具的内置默认值。默认样式影响新建画线。ID、锚点、文字内容、锁定、隐藏和图层位置不会保存为工具默认值。

## 兼容原有 HTTP 请求

原来的 `hline`、`text` 和 `trend` 请求继续支持：

```json
{"kind":"hline","price":82500,"color":"#FF9800","text":"阻力线"}
```

```json
{"kind":"trend","price":79000,"price2":83000}
```

原有请求接受 `time`、`time2`。省略时间戳时保留之前的默认行为。其他绘图工具使用 `points`。

不要将 `points` 与原有的 `price`、`price2`、`time`、`time2` 字段混用。

## 错误

未知工具、锚点数量错误、缺少必需坐标或无效样式都会在保存画线前失败。HTTP 返回错误响应。MCP 返回 `isError: true` 和错误文字。

正在编辑画线设置时，画线修改和默认样式修改暂时不可用。错误会提示先关闭画线设置弹窗。普通应用设置弹窗不影响绘图创建。
