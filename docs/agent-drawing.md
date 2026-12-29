# Drawing API reference

The local HTTP API and MCP server expose the drawing tools registered in the OpenBar UI. Adding a UI drawing tool also adds that tool to the API catalog and creation endpoint.

Enable the local API in **Settings > Local API**. The default address is `http://127.0.0.1:19836`. The settings page provides the MCP connection command.

## Operations

| MCP tool | HTTP endpoint | Result |
| --- | --- | --- |
| `drawing_tools` | `GET /api/drawing/tools` | Current tools, point counts, anchors, applicable style fields, and the style schema |
| `drawing_create` | `POST /api/drawing` | The created drawing and its ID |
| `drawing_list` | `GET /api/drawing` | Filtered drawings, total count, chart state, and computed readouts |
| `drawing_update` | `PATCH` or `PUT /api/drawing` | Update an existing drawing by ID |
| `drawing_delete` | `DELETE /api/drawing` | Delete an existing drawing by ID |
| `drawing_clear` | `POST /api/drawing/clear` | Clear the target market's drawings |
| `drawing_copy` | `POST /api/drawing/copy` | Duplicate a drawing with a new ID, using the UI's offset |
| `drawing_select` | `POST /api/drawing/select` | Select a drawing, optionally opening its settings |
| `drawing_reorder` | `POST /api/drawing/reorder` | Change its visual order |
| `drawing_undo`, `drawing_redo` | `POST /api/drawing/undo`, `POST /api/drawing/redo` | Step through the target chart's drawing history |
| `drawing_state` | `POST /api/drawing/state` | Read or set global drawing visibility and locking |
| `drawing_defaults` | `GET` or `POST /api/drawing/defaults` | Read, set, or reset a tool's saved style defaults |
| `drawing_measure` | `POST /api/drawing/measure` | Measure two anchors without saving a drawing |

Every tool is also available through `POST /api/tools/{name}`, with the same arguments as MCP. See the [Agent API reference](agent-api.md).

Requests default to the active chart. The resulting drawing uses normal chart rendering, persistence, editing, and undo. Switching intervals preserves its timestamp anchors.

The temporary measure ruler leaves no saved drawing and is not a drawing kind.

## Creation request

Send HTTP requests with `Content-Type: application/json`. MCP `drawing_create` accepts the same canonical request fields.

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
		"text": "Resistance",
		"extR": true
	}
}
```

| Field | Meaning |
| --- | --- |
| `kind` | A tool kind returned by `drawing_tools` |
| `points` | Anchors in the order given by the tool catalog |
| `points[].time` | K-line open time in Unix milliseconds |
| `points[].price` | A finite price |
| `style` | Optional drawing settings described by `styleSchema` |
| `symbol` | Exact symbol of an already-open chart |
| `chartId` | A 1-based chart index from `chart_list` in the main window's current tab; `0` selects that window's active chart |
| `pane` | Indicator kind for a drawing in an indicator pane, for example `rsi` |
| `paneId` | Exact indicator instance ID from `chart_list` |

Fixed-point tools require exactly their registered point count. Brush and path accept multiple points. The catalog provides each tool's minimum count and each anchor's required coordinates.

A request accepts at most 10,000 anchors and 1 MiB of JSON. Omitted optional coordinates use the last displayed bar's time and close price.

Horizontal lines require a price. Vertical lines and anchored VWAP require a time. Most other anchors require both. Long and short positions use entry, target, stop, and right-boundary anchors, in that order.

`symbol` selects the active matching chart or a unique open match. An ambiguous match requires `chartId`. A supplied `symbol` must match the supplied `chartId`; drawing requests never switch markets.

Omit `pane` and `paneId` to draw on the candles. If an indicator kind has multiple panes, use `paneId`. Positions, anchored VWAP, and fixed-range volume profiles use candle data and cannot be placed in indicator panes.

## Editing and selection

Updates use an existing `id` and one or more of `points`, `style`, `text`, `color`, `pane`, or `paneId`. Omitted values remain unchanged. The drawing keeps its ID and kind.

`drawing_reorder` accepts `move` as `front`, `forward`, `backward`, or `back`. `drawing_select` accepts `id` and optional `openSettings`. An ID of `0` clears selection.

`drawing_state` accepts optional `hidden` and `locked` booleans. These control the global switches and preserve each drawing's own flags.

## Listing and readouts

`drawing_list` accepts `symbol`, `chartId`, `id`, `kind`, `paneId`, `offset`, `limit`, and `detail`. `paneId: 0` selects candle drawings. `limit: 0` returns every match. The result includes `total` before pagination and `state` with `canUndo`, `canRedo`, `selectedId`, `hidden`, and `locked`.

Drawings include their persisted `pane` and `paneId`, `effectiveVisible`, `effectiveLocked`, `selected`, and their full saved style. Effective visibility also accounts for the global switch, interval visibility, and the indicator pane's availability.

Supported drawings include `metrics`: position quantity and risk/reward amounts; anchored VWAP values and deviation bands; volume-profile POC, VAH, and VAL; range measurements; and line values and slopes. These readouts use displayed bars and respect replay.

An anchored VWAP gives its latest value. `detail: true` adds its value at every bar (`series`) and each volume profile's `bins`. The answer is large, so use it with `id`.

Position readouts include current price and current profit or loss. A line's `value` uses the current axis at the last displayed bar, with logarithmic interpolation on a log axis. `slopePerBar` and `slopePerMs` are raw price change rates between anchors; `angleDegrees` is its screen angle on the current chart.

`drawing_measure` takes two complete time/price anchors. It returns price and percent change, signed bar count, duration in milliseconds, and inclusive volume. It leaves both saved drawings and the UI ruler unchanged.

## Styles

`styleSchema` comes from the persisted drawing structure. It includes the UI's colors, line width, line style, text, fill, extensions, Fibonacci levels, position sizing, visibility, and lock settings. Drawing identity and anchors are set outside `style`.

Omitted settings retain the tool's saved defaults. Explicit `false` and zero values are applied.

| Setting | Values |
| --- | --- |
| `color`, `fill`, `textColor` | Hex color strings |
| `style` | `0` solid, `1` dashed, `2` dotted |
| Three-state settings such as `back`, `mid`, and `labels` | `0` tool default, `1` on, `2` off |
| `levels` | Array of `{ "v": number, "c": hex color, "off": boolean }` |

Query the catalog for the full current schema. New persisted style fields are exposed through that schema.

Each tool also includes `styleFields`, the style fields it uses. `styleSchema` describes the fields; `drawing_defaults` returns the saved defaults.

`drawing_defaults` uses `action: "get"`, `"set"`, or `"reset"`. Omit `kind` on get to read every tool's defaults. Set requires `kind` and `style`; reset restores that tool's builtin defaults. Default changes apply to new drawings. Identity, anchors, text content, locking, hiding, and layer placement are not saved as tool defaults.

## Legacy HTTP requests

The existing `hline`, `text`, and `trend` requests remain supported:

```json
{"kind":"hline","price":82500,"color":"#FF9800","text":"Resistance"}
```

```json
{"kind":"trend","price":79000,"price2":83000}
```

Legacy requests accept `time` and `time2`. Omitted timestamps keep the previous default behavior. Use `points` for other drawing tools.

Do not combine `points` with the legacy `price`, `price2`, `time`, or `time2` fields.

## Errors

Unknown tool kinds, invalid point counts, missing required coordinates, and invalid style values fail before any drawing is saved. HTTP returns an error response. MCP returns `isError: true` with the error text.

Drawing mutations and default changes are temporarily unavailable while a drawing's settings dialog is being edited. The error asks you to close that dialog first. The ordinary application settings dialog does not block drawing creation.
