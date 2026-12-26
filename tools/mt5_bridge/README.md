# OpenBar MT5 bridge

Shows every market of your MetaTrader 5 terminal in OpenBar: your broker's symbols, MT5's own candles
and timeframes, and live bars and prices. ([中文说明](../../README.zh-CN.md#metatrader-5))

It only **reads** market data. It places no orders, does not look at your account, sends nothing off this
computer, and answers programs on this computer only: requests from web pages are refused.

## Set up (Windows)

1. Open MT5 and log in (a demo account works). Keep it open.
2. Install [Python 3.12](https://www.python.org/downloads/) (64-bit), then:

   ```
   pip install MetaTrader5 aiohttp tzdata
   ```

3. Download [`mt5_bridge.py`](https://raw.githubusercontent.com/margbug01/OpenBar/main/tools/mt5_bridge/mt5_bridge.py) and start it:

   ```
   python mt5_bridge.py
   ```

   It prints `OpenBar MT5 bridge on http://127.0.0.1:8765`. Leave this window open.
4. In OpenBar, press `Ctrl+K`, set **Exchange** to **MT5**, and pick a market. If the bridge was not
   running yet, click **Retry**.

OpenBar connects to the bridge only once you pick MT5 there, or while you have an MT5 market open or watched.

## Options

| Option | What it does |
| --- | --- |
| `--server-tz auto` | The broker's server time. `auto` reads it off live prices. `ny` is UTC+2/+3 with US daylight saving, `eu` the same with European daylight saving, and a number like `0` or `3` a fixed offset. |
| `--port 8766` | Use another port. Start OpenBar with the environment variable `OPENBAR_MT5_URL=http://127.0.0.1:8766`. |
| `--terminal "C:\...\terminal64.exe"` | Use a specific or portable MT5 install. |

## Things to know

- **Server time.** MT5 writes times in the broker's server time, and the bridge turns them into UTC. When
  markets are shut there are no live prices to read it off, so the bridge uses the last one it saved
  (in `mt5_bridge_state.json` beside it), or `ny`. `ny` and `eu` differ only for a few weeks in March and
  around the end of October: outside those weeks `auto` cannot tell them apart and takes `ny`. If candles
  are hours off from MT5's, set `--server-tz` yourself.
- **Market Watch.** Opening a symbol that is not in your Market Watch adds it there.
- **Volume** is MT5's tick volume, or the real volume where the broker has it. **Prices** are the bid.
- **Test without MT5:** `pip install aiohttp numpy tzdata`, then `python test_bridge.py`.
