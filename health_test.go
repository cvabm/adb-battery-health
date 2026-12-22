package main

import "testing"

func TestParseHealthHALDump(t *testing.T) {
	text := `
DUMP OF SERVICE android.hardware.health.IHealth/default:
cycle count: 1556
Full charge: 3722000
getHealthInfo -> HealthInfo{batteryCycleCount: 1556, batteryFullChargeUah: 3722000, batteryFullChargeDesignCapacityUah: 5000000}
--------- 0.034s was the duration of dumpsys android.hardware.health.IHealth/default
`
	s := parseHealthText(text)
	if !s.HasFull || s.FullUAh != 3722000 {
		t.Fatalf("full charge = %+v", s)
	}
	if !s.HasDesign || s.DesignUAh != 5000000 {
		t.Fatalf("design = %+v", s)
	}
	if !s.HasCycles || s.Cycles != 1556 {
		t.Fatalf("cycles = %+v", s)
	}
	res := buildResult(Device{}, LiveBattery{}, s, "test")
	if !res.HasHealth {
		t.Fatal("expected health percent")
	}
	if res.HealthPct < 74.4 || res.HealthPct > 74.5 {
		t.Fatalf("health pct = %.2f", res.HealthPct)
	}
	if res.AdviceLevel != "warn" {
		t.Fatalf("advice = %s %s", res.AdviceLevel, res.Advice)
	}
}

func TestParseLiveBattery(t *testing.T) {
	text := `
Current Battery Service state:
  AC powered: false
  USB powered: true
  status: 2
  health: 2
  level: 50
  voltage: 3818
  temperature: 285
`
	live := parseLiveBattery(text)
	if live.Level != 50 || live.VoltageMV != 3818 {
		t.Fatalf("live = %+v", live)
	}
	if live.Temperature < 28.4 || live.Temperature > 28.6 {
		t.Fatalf("temp = %.1f", live.Temperature)
	}
	if live.Status != "充电中" {
		t.Fatalf("status = %s", live.Status)
	}
}
