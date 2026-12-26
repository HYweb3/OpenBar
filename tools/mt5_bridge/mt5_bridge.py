#!/usr/bin/env python3
"""OpenBar MT5 bridge: serves a running MetaTrader 5 terminal's market data on localhost.

Windows only (the MetaTrader5 package talks to the terminal installed on the same PC).
Read-only: it never places, changes or closes an order.

    pip install MetaTrader5 aiohttp tzdata
    python mt5_bridge.py                      # http://127.0.0.1:8765
    python mt5_bridge.py --terminal "C:\\Program Files\\MetaTrader 5\\terminal64.exe"

Endpoints (JSON; times are Unix milliseconds in UTC):
    GET /symbols                             every symbol the server has
    GET /symbol?name=EURUSD                  one symbol
    GET /candles?symbol=&tf=M5&to=&count=    bars opening at or before `to` (newest when omitted)
    WS  /ws/bars?symbol=&tf=M5               the forming bar, and each bar as it closes
    WS  /ws/quotes?symbols=A,B,C             price changes: {"s","p","o","t"}
"""
import argparse
import asyncio
import json
import os
import sys
import time
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone
from zoneinfo import ZoneInfo

import MetaTrader5 as mt5
from aiohttp import web

TF_NAMES = ["M1", "M2", "M3", "M4", "M5", "M6", "M10", "M12", "M15", "M20", "M30",
            "H1", "H2", "H3", "H4", "H6", "H8", "H12", "D1", "W1", "MN1"]
TF = {n: getattr(mt5, "TIMEFRAME_" + n) for n in TF_NAMES}
MAX_PAGE = 5000
STATE_FILE = os.path.join(os.path.dirname(os.path.abspath(__file__)), "mt5_bridge_state.json")

# One thread talks to the terminal, so its calls never overlap.
EXEC = ThreadPoolExecutor(max_workers=1)


async def on_mt5(fn, *args):
    return await asyncio.get_running_loop().run_in_executor(EXEC, lambda: fn(*args))


class BridgeError(Exception):
    def __init__(self, text, status=502):
        super().__init__(text)
        self.status = status


class Clock:
    """MT5 stamps bars and ticks in the broker's server time, written as if it were UTC.

    mode "ny":    the usual forex broker, whose day turns at 17:00 New York (UTC+2, UTC+3 in US summer)
    mode "eu":    Eastern European time (UTC+2, UTC+3 in European summer, which starts and ends on other days)
    mode "fixed": a constant offset in seconds (a broker on UTC, or one that ignores daylight saving)
    """
    ZONES = {"ny": (ZoneInfo("America/New_York"), 7 * 3600), "eu": (ZoneInfo("Europe/Athens"), 0)}

    def __init__(self, mode, fixed=0):
        self.mode, self.fixed = mode, fixed

    def __eq__(self, other):
        return isinstance(other, Clock) and (self.mode, self.fixed) == (other.mode, other.fixed)

    def offset(self, utc):
        if self.mode == "fixed":
            return self.fixed
        zone, ahead = self.ZONES[self.mode]
        return datetime.fromtimestamp(utc, zone).utcoffset().total_seconds() + ahead

    def to_utc(self, server_ts):
        if self.mode == "fixed":
            return server_ts - self.fixed
        for off in (3 * 3600, 2 * 3600):  # summer first
            if self.offset(server_ts - off) == off:
                return server_ts - off
        return server_ts - 2 * 3600  # the hour the clocks skip in spring

    def to_server(self, utc):
        return utc + self.offset(utc)

    def __str__(self):
        if self.mode == "fixed":
            return "UTC%+g" % (self.fixed / 3600)
        return "UTC+2/+3 with %s daylight saving" % {"ny": "US", "eu": "European"}[self.mode]


CLOCKS = {"ny": Clock("ny"), "eu": Clock("eu")}
CLOCK = CLOCKS["ny"]


def newest_tick(names):
    """The time of the last price in Market Watch, server time."""
    ticks = (mt5.symbol_info_tick(n) for n in names)
    return max((t.time_msc / 1000 for t in ticks if t), default=0)


async def measure_offset(timeout=15, settle=3):
    """The server's offset from UTC, read off prices as they come; None when none do (markets are shut).

    A last price may be hours old, or be loading as the terminal connects. Live ones move on
    as fast as this computer's clock, for at least settle seconds.
    """
    names = [s.name for s in await on_mt5(mt5.symbols_get) or () if s.visible]
    end = time.time() + timeout
    last, start = await on_mt5(newest_tick, names), None
    while time.time() < end:
        await asyncio.sleep(0.05)
        tick = await on_mt5(newest_tick, names)
        if tick <= last:
            continue
        last, now = tick, time.time()
        if start and abs((tick - start[0]) - (now - start[1])) > 2:
            start = None
        start = start or (tick, now)
        if now - start[1] >= settle:
            off = round((tick - now) / 1800) * 1800
            # Further from a half hour than that, this computer's clock is wrong.
            return off if abs(tick - now - off) <= 300 and abs(off) <= 14 * 3600 else None
    return None


def pick_clock(offset, current, now):
    """The clock that reads offset now: the current one if it still does."""
    for c in (current, *CLOCKS.values()):
        if c and c.offset(now) == offset:
            return c
    return Clock("fixed", offset)


def load_state():
    try:
        with open(STATE_FILE) as f:
            d = json.load(f)
        return Clock(d["mode"], d["fixed"])
    except (OSError, ValueError, KeyError):
        return None


def save_state(c):
    try:
        with open(STATE_FILE, "w") as f:
            json.dump({"mode": c.mode, "fixed": c.fixed}, f)
    except OSError:
        pass


async def refresh_clock():
    """Reads the server's offset while markets are open; False, keeping the clock there is, while they are shut."""
    global CLOCK
    off = await measure_offset()
    if off is None:
        return False
    c = pick_clock(off, CLOCK, time.time())
    if c != CLOCK:
        CLOCK = c
        print("server time: %s" % c)
    save_state(c)
    return True


async def keep_clock():
    while True:
        await asyncio.sleep(300)
        await refresh_clock()


def last_error():
    code, text = mt5.last_error()
    return "%s (%s)" % (text, code)


def info_json(i):
    return {
        "name": i.name,
        "description": i.description,
        "path": i.path,
        "digits": i.digits,
        "tick_size": i.trade_tick_size or i.point,
        "quote": i.currency_profit,
    }


def ensure_symbol(name):
    """Puts a symbol in Market Watch, where the terminal keeps its history and quotes."""
    info = mt5.symbol_info(name)
    if info is None:
        raise BridgeError("unknown symbol %s" % name, 404)
    if not info.visible and not mt5.symbol_select(name, True):
        raise BridgeError("cannot add %s to Market Watch: %s" % (name, last_error()))


def bar_json(r):
    vol = float(r["real_volume"]) if "real_volume" in r.dtype.names and r["real_volume"] > 0 else float(r["tick_volume"])
    return {"t": int(CLOCK.to_utc(int(r["time"])) * 1000), "o": float(r["open"]), "h": float(r["high"]),
            "l": float(r["low"]), "c": float(r["close"]), "v": vol}


def fetch_rates(name, tf, to_ms, count):
    ensure_symbol(name)
    if to_ms is None:
        return mt5.copy_rates_from_pos(name, tf, 0, count)
    when = datetime.fromtimestamp(CLOCK.to_server(to_ms / 1000), tz=timezone.utc)
    return mt5.copy_rates_from(name, tf, when, count)


# --- HTTP ---------------------------------------------------------------

def from_web_page(request):
    """Whether a browser sent this for a page: a request of its own (Origin), an image or a
    script (Sec-Fetch-Site), or one to a name the page's owner pointed at this computer (Host)."""
    return ("Origin" in request.headers or request.headers.get("Sec-Fetch-Site", "none") != "none"
            or request.host.partition(":")[0].lower() not in ("127.0.0.1", "localhost"))


@web.middleware
async def guard(request, handler):
    if from_web_page(request):
        return web.json_response({"error": "web pages may not read this"}, status=403)
    try:
        return await handler(request)
    except BridgeError as e:
        return web.json_response({"error": str(e)}, status=e.status)
    except (KeyError, ValueError) as e:
        return web.json_response({"error": "bad request: %s" % e}, status=400)


async def symbols(request):
    got = await on_mt5(mt5.symbols_get)
    if got is None:
        raise BridgeError("terminal has no symbols: %s" % last_error())
    return web.json_response({"symbols": [info_json(i) for i in got]})


async def symbol(request):
    name = request.query["name"]
    info = await on_mt5(mt5.symbol_info, name)
    if info is None:
        raise BridgeError("unknown symbol %s" % name, 404)
    return web.json_response(info_json(info))


async def candles(request):
    q = request.query
    name, tf = q["symbol"], q["tf"]
    if tf not in TF:
        raise BridgeError("unknown timeframe %s" % tf, 400)
    count = min(max(int(q.get("count", 1000)), 1), MAX_PAGE)
    to_ms = int(q["to"]) if q.get("to") else None
    rows = None
    for _ in range(12):  # a symbol just added to Market Watch loads its history a moment
        rows = await on_mt5(fetch_rates, name, TF[tf], to_ms, count)
        if rows is not None and len(rows) > 0:
            break
        await asyncio.sleep(0.25)
    if rows is None:
        raise BridgeError("no candles for %s: %s" % (name, last_error()))
    return web.json_response({"candles": [bar_json(r) for r in rows]})


# --- WebSockets ---------------------------------------------------------

async def drain(ws):
    async for _ in ws:  # reading is what notices the client has left
        pass


def bar_key(r):
    return (float(r["open"]), float(r["high"]), float(r["low"]), float(r["close"]), int(r["tick_volume"]))


async def ws_bars(request):
    name, tf = request.query["symbol"], request.query["tf"]
    ws = web.WebSocketResponse(heartbeat=20)
    await ws.prepare(request)
    reader = asyncio.create_task(drain(ws))
    try:
        if tf not in TF:
            raise BridgeError("unknown timeframe %s" % tf, 400)
        await on_mt5(ensure_symbol, name)
        last_t, last_key, clock = None, None, CLOCK
        while not ws.closed and CLOCK is clock:  # ends for OpenBar to ask for the bars again
            rows = await on_mt5(mt5.copy_rates_from_pos, name, TF[tf], 0, 2)
            if rows is not None and len(rows):
                cur = rows[-1]
                t = int(cur["time"])
                if last_t is not None and t != last_t:  # a new bar opened: the old one is final
                    prev = [r for r in rows if int(r["time"]) == last_t]
                    if not prev:  # more than a bar went by, the computer asleep
                        break
                    await ws.send_json({**bar_json(prev[0]), "closed": True, "at": int(time.time() * 1000)})
                    last_key = None
                if bar_key(cur) != last_key:
                    await ws.send_json({**bar_json(cur), "closed": False, "at": int(time.time() * 1000)})
                    last_key = bar_key(cur)
                last_t = t
            await asyncio.sleep(0.1)
    except BridgeError as e:
        if not ws.closed:
            await ws.send_json({"error": str(e)})
    except (ConnectionResetError, asyncio.CancelledError):
        pass
    finally:
        reader.cancel()
        await ws.close()
    return ws


def poll_quotes(names, last, opens):
    """One pass over the symbols: those whose price moved since the last pass."""
    out, now = [], time.time()
    for n in names:
        t = mt5.symbol_info_tick(n)
        if t is None:
            continue
        price = t.bid if t.bid > 0 else t.last
        if price <= 0 or last.get(n) == price:
            continue
        last[n] = price
        o = opens.get(n)
        if o is None or now - o[1] > 60:  # the day's open, read again each minute
            d = mt5.copy_rates_from_pos(n, TF["D1"], 0, 1)
            o = (float(d[0]["open"]) if d is not None and len(d) else 0.0, now)
            opens[n] = o
        out.append({"s": n, "p": price, "o": o[0], "t": int(CLOCK.to_utc(t.time_msc / 1000) * 1000)})
    return out


def select_all(names):
    bad = []
    for n in names:
        try:
            ensure_symbol(n)
        except BridgeError:
            bad.append(n)
    return bad


async def ws_quotes(request):
    names = [s for s in request.query["symbols"].split(",") if s]
    ws = web.WebSocketResponse(heartbeat=20)
    await ws.prepare(request)
    reader = asyncio.create_task(drain(ws))
    try:
        bad = await on_mt5(select_all, names)
        names = [n for n in names if n not in bad]
        last, opens = {}, {}
        while not ws.closed:
            for q in await on_mt5(poll_quotes, names, last, opens):
                await ws.send_json(q)
            await asyncio.sleep(0.1)
    except (ConnectionResetError, asyncio.CancelledError):
        pass
    finally:
        reader.cancel()
        await ws.close()
    return ws


# --- main ---------------------------------------------------------------

def make_app():
    app = web.Application(middlewares=[guard])
    app.add_routes([
        web.get("/symbols", symbols), web.get("/symbol", symbol), web.get("/candles", candles),
        web.get("/ws/bars", ws_bars), web.get("/ws/quotes", ws_quotes),
    ])
    return app


async def terminal_closed(every=5):
    """Waits until the terminal no longer answers, three times in a row: it may be slow once."""
    misses = 0
    while misses < 3:
        await asyncio.sleep(every)
        misses = 0 if await on_mt5(mt5.terminal_info) else misses + 1


async def run(port, auto):
    if auto:
        print("reading the broker's server time off live prices...")
        if not await refresh_clock():
            print("no live prices (markets are shut?): taking the server time as %s; --server-tz sets another" % CLOCK)
        clock_task = asyncio.create_task(keep_clock())  # noqa: F841  (asyncio keeps no reference to it)
    runner = web.AppRunner(make_app())
    await runner.setup()
    await web.TCPSite(runner, "127.0.0.1", port).start()
    print("OpenBar MT5 bridge on http://127.0.0.1:%d  (server time: %s)" % (port, CLOCK))
    await terminal_closed()
    sys.exit("The MT5 terminal closed. Open it, log in, then start the bridge again.")


def server_tz(text):
    if text == "auto":
        return None
    return CLOCKS.get(text) or Clock("fixed", float(text) * 3600)


def main():
    global CLOCK
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--port", type=int, default=8765)
    p.add_argument("--terminal", help="path to terminal64.exe, for a portable or second terminal")
    p.add_argument("--server-tz", default="auto", type=server_tz,
                   help='the broker\'s server time: "auto", "ny" (UTC+2/+3 with US daylight saving), '
                        '"eu" (UTC+2/+3 with European daylight saving), or hours from UTC like "3" or "0"')
    args = p.parse_args()
    if not (mt5.initialize(args.terminal) if args.terminal else mt5.initialize()):
        sys.exit("cannot start MT5: %s\nOpen the terminal, log in to an account, then try again." % last_error())
    CLOCK = args.server_tz or load_state() or CLOCK
    try:
        asyncio.run(run(args.port, auto=args.server_tz is None))
    except KeyboardInterrupt:
        pass
    finally:
        mt5.shutdown()


if __name__ == "__main__":
    main()
