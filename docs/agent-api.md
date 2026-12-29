# Agent API reference

OpenBar's HTTP API and MCP server use the same tool registry. Every tool in MCP's `tools/list` is also available through HTTP.

Enable the local API in **Settings > Local API**. The default port is `19836`.

## Shared tool interface

| HTTP endpoint | Result |
| --- | --- |
| `GET /api/tools` | The same tool names, descriptions, and input schemas as MCP `tools/list` |
| `POST /api/tools/{name}` | The named tool's result |

Send the tool's arguments as a JSON object with `Content-Type: application/json`. MCP uses the same object in `tools/call.arguments`. HTTP returns the result directly; MCP wraps it in content and structured content.

The catalog is the reference for accepted arguments and available tools. Newly registered tools appear in both transports.

```http
POST /api/tools/pine_read
Content-Type: application/json
Authorization: Bearer YOUR_LOCAL_API_KEY

{"name":"my-indicator"}
```

## Capabilities

| Capability | Tools |
| --- | --- |
| Chart state and bars | `chart_state`, `chart_bars`, `history_bars` |
| Chart selection and settings | `chart_list`, `chart_update` |
| Active chart and time in sight | `chart_select`, `chart_goto` |
| Bar replay | `replay_start`, `replay_step`, `replay_state`, `replay_stop` |
| Chart image and CSV | `chart_snapshot`, `chart_export` |
| Market analysis | `footprint`, `gex_report`, `derivatives`, `liquidations`, `liquidation_levels` |
| Pine scripts | `pine_read`, `pine_write` |
| Drawings | See [Drawing API reference](agent-drawing.md) |
| Price alerts | `alert_create` |
| Notes | `notes_list`, `notes_create` |

Chart tools use the main window's current tab. `chart_list` identifies its open charts and indicator instances, including cells temporarily hidden by the layout. Chart IDs are indices in that window; query again after changing the layout or tab. Drawing requests can select a chart explicitly.

## Selecting a chart and bar replay

`chart_select` makes a chart the layout shows the active one, as a click on it does. `chart_goto` scrolls a chart and leaves the active one alone. A `time` is Unix milliseconds, RFC 3339, or a local date such as `2026-12-02 09:30`, read in `timezone` (an IANA name) or else the chart's.

```json
{"time": "2026-12-02 09:30", "timezone": "America/New_York"}
```

`replay_start` with this shows only bars that had closed by then. With the layout's **Replay** sync on, charts of other markets follow to the same time. `replay_step` takes `bars` (negative to go back) or a `time`, at most 300 bars a call, and `stepped` in the answer says how many it moved.

| Answer | Meaning |
| --- | --- |
| `until`, `untilTime` | When the newest bar shown closed, in Unix ms and as RFC 3339 |
| `loading` | Older bars are still on their way; ask `replay_state` again |
| `charts[].role` | `lead`, `following` or `live` |

Calls that would act against the user are refused with a reason:

- `chart_select`, `replay_start`, and `chart_update` to another market, while a dialog is open.
- `chart_select` or `chart_update` to another market, and any `replay_start`, while the live trading bar is open.
- `replay_start` and `replay_stop` when they would discard the replay's paper trades or orders. Pass `discardTrades: true` only after the user agreed.

`POST /api/chart` is `chart_update` and refuses the same. Changing only the interval is always allowed.

A time before the market's first bar is an error that repeats the time as it was read. In a replay `chart_bars`, `chart_export`, `chart_snapshot` and `footprint` stop at the replay's time. `lastPrice` in `chart_state`, `history_bars` and the derivatives tools do not.

## Pine scripts

| MCP tool | HTTP alias | Behavior |
| --- | --- | --- |
| `pine_read` | `GET /api/pine?name=NAME` | Read one script and its source; omit `name` to list scripts |
| `pine_write` | `POST /api/pine` | Compile and save a script, or compile without saving |

Both aliases also remain available through `/api/tools/{name}`.

The script's `name` is its filename without `.pine`. Its returned `title` is the title declared by `indicator()` or `strategy()`.

The Pine tools require `Authorization: Bearer YOUR_LOCAL_API_KEY` over HTTP and MCP alike. This applies to `/api/pine`, `/api/tools/pine_read`, and `/api/tools/pine_write`. The key is in the MCP connection command copied from the settings page. An HTTP request without a valid key returns `401`. No other tool needs the key.

Saving also requires **Allow AI to modify scripts** to be enabled and confirmed in OpenBar's settings. Reads and `check_only` do not require this permission.

```json
{
	"name": "my-indicator",
	"source": "//@version=6\nindicator(\"My indicator\", overlay=true)\nplot(close)\n",
	"check_only": true
}
```

`check_only: true` compiles without saving. A compile error reports its source location and leaves the saved file unchanged. A successful save keeps the previous file in the scripts folder's `backup` folder and updates charts using the script.

Scripts used for active trading, outgoing signals, or an open editor retain the same restrictions in both transports.

## Images and CSV

`chart_snapshot` returns a PNG as `{ "mimeType": "image/png", "data": "BASE64" }`. MCP also includes an image content block.

The existing `GET /api/snapshot.png` returns the raw PNG. `GET /api/export.csv` returns raw CSV. The shared tools return structured results for clients using either transport.

## Existing HTTP paths

The state, bars, history, chart, drawing, alert, notes, PNG, and CSV endpoints remain available. Their service implementations are shared with the tool interface.

## Errors

Invalid arguments fail before a mutation is saved. HTTP returns an error status and JSON error text. MCP reports the error through its tool result. An unknown HTTP tool name returns `404`.

When a history query succeeds partially, HTTP returns `400` while retaining the fetched `bars`, pagination information, and structured `error`. MCP returns the same data with `isError: true`.

Requests are limited to 1 MiB. Pine source is limited to 256 KiB. The API binds to loopback.
