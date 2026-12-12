package main

import "testing"

func TestPineEnvWiresLotAndThemeToBuiltins(t *testing.T) {
	a := testApp()
	a.symbol = "BTCUSDT.P"
	a.pal = paletteFor(true)
	env, _ := a.pineEnv()
	if env.MinContract <= 0 || env.MinContract > 0.5 {
		t.Fatalf("syminfo.mincontract was not wired: %v", env.MinContract)
	}
	if env.FgColor == 0 || env.BgColor == 0 {
		t.Fatalf("chart colors were not wired: fg=%#x bg=%#x", env.FgColor, env.BgColor)
	}
}
