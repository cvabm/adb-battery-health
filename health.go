package main

import (
	"archive/zip"
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

type Device struct {
	Serial    string
	State     string
	Model     string
	Product   string
	Market    string
	Android   string
	HyperOS   string
	Label     string
}

type LiveBattery struct {
	Level       int
	Temperature float64
	VoltageMV   int
	Status      string
	USBPowered  bool
	ACPowered   bool
}

type HealthResult struct {
	Device       Device
	Live         LiveBattery
	FullMAh      float64
	DesignMAh    float64
	HealthPct    float64
	Cycles       int
	HasFull      bool
	HasDesign    bool
	HasHealth    bool
	HasCycles    bool
	Source       string
	Advice       string
	AdviceLevel  string
	Formula      string
}

type healthSample struct {
	FullUAh   int64
	DesignUAh int64
	Cycles    int
	HasFull   bool
	HasDesign bool
	HasCycles bool
}

var (
	reCycleLine   = regexp.MustCompile(`(?i)cycle count:\s*(\d+)`)
	reFullLine    = regexp.MustCompile(`(?i)(?:^|\s)Full charge:\s*(\d+)`)
	reCycleInfo   = regexp.MustCompile(`batteryCycleCount:\s*(\d+)`)
	reFullUAh     = regexp.MustCompile(`batteryFullChargeUah:\s*(\d+)`)
	reDesignUAh   = regexp.MustCompile(`batteryFullChargeDesignCapacityUah:\s*(\d+)`)
	reLearnedMAh  = regexp.MustCompile(`Last learned battery capacity:\s*([0-9.]+)\s*mAh`)
	reBatteryLine = regexp.MustCompile(`(?m)^\s*([A-Za-z ]+):\s*(.+)\s*$`)
)

func parseHealthText(text string) healthSample {
	var s healthSample
	if m := reDesignUAh.FindStringSubmatch(text); len(m) == 2 {
		s.DesignUAh = atoi64(m[1])
		s.HasDesign = s.DesignUAh > 0
	}
	if m := reFullUAh.FindStringSubmatch(text); len(m) == 2 {
		s.FullUAh = atoi64(m[1])
		s.HasFull = s.FullUAh > 0
	}
	if !s.HasFull {
		if m := reFullLine.FindStringSubmatch(text); len(m) == 2 {
			s.FullUAh = atoi64(m[1])
			s.HasFull = s.FullUAh > 0
		}
	}
	if !s.HasFull {
		if m := reLearnedMAh.FindStringSubmatch(text); len(m) == 2 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && v > 0 {
				s.FullUAh = int64(v * 1000)
				s.HasFull = true
			}
		}
	}
	if m := reCycleInfo.FindStringSubmatch(text); len(m) == 2 {
		s.Cycles = atoi(m[1])
		s.HasCycles = true
	}
	if !s.HasCycles {
		if m := reCycleLine.FindStringSubmatch(text); len(m) == 2 {
			s.Cycles = atoi(m[1])
			s.HasCycles = true
		}
	}
	return s
}

func parseBugreportZip(path string) (healthSample, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return healthSample{}, err
	}
	defer zr.Close()

	var best *zip.File
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		base := name
		if i := strings.LastIndex(name, "/"); i >= 0 {
			base = name[i+1:]
		}
		if strings.HasPrefix(base, "bugreport-") && strings.HasSuffix(base, ".txt") {
			if best == nil || f.UncompressedSize64 > best.UncompressedSize64 {
				best = f
			}
		}
	}
	if best == nil {
		return healthSample{}, fmt.Errorf("bugreport 里没有找到主报告文本")
	}
	rc, err := best.Open()
	if err != nil {
		return healthSample{}, err
	}
	defer rc.Close()
	return parseHealthReader(rc)
}

func parseHealthReader(r io.Reader) (healthSample, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	var b strings.Builder
	inHAL := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "DUMP OF SERVICE android.hardware.health.IHealth/default") {
			inHAL = true
			b.Reset()
		}
		if inHAL {
			b.WriteString(line)
			b.WriteByte('\n')
			if strings.Contains(line, "was the duration of dumpsys android.hardware.health.IHealth/default") {
				sample := parseHealthText(b.String())
				if sample.HasFull {
					return sample, nil
				}
				inHAL = false
			}
			continue
		}
		if strings.Contains(line, "batteryFullChargeUah:") ||
			strings.Contains(line, "Full charge:") ||
			strings.Contains(line, "cycle count:") ||
			strings.Contains(line, "Last learned battery capacity:") ||
			strings.Contains(line, "batteryFullChargeDesignCapacityUah:") {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	if err := scanner.Err(); err != nil {
		return healthSample{}, err
	}
	sample := parseHealthText(b.String())
	if !sample.HasFull {
		return sample, fmt.Errorf("报告里没有读到满电容量")
	}
	return sample, nil
}

func parseLiveBattery(text string) LiveBattery {
	live := LiveBattery{Status: "未知"}
	matches := reBatteryLine.FindAllStringSubmatch(text, -1)
	kv := map[string]string{}
	for _, m := range matches {
		kv[strings.TrimSpace(m[1])] = strings.TrimSpace(m[2])
	}
	live.Level = atoi(kv["level"])
	live.VoltageMV = atoi(kv["voltage"])
	if t := atoi(kv["temperature"]); t != 0 {
		live.Temperature = float64(t) / 10
	}
	live.USBPowered = kv["USB powered"] == "true"
	live.ACPowered = kv["AC powered"] == "true"
	switch kv["status"] {
	case "2":
		live.Status = "充电中"
	case "3":
		live.Status = "放电中"
	case "4":
		live.Status = "未充电"
	case "5":
		live.Status = "已充满"
	default:
		if live.USBPowered || live.ACPowered {
			live.Status = "充电中"
		} else {
			live.Status = "使用中"
		}
	}
	return live
}

func uahToMAh(uah int64) float64 {
	if uah <= 0 {
		return 0
	}
	if uah > 20000 {
		return float64(uah) / 1000
	}
	return float64(uah)
}

func buildResult(dev Device, live LiveBattery, sample healthSample, source string) HealthResult {
	res := HealthResult{
		Device:    dev,
		Live:      live,
		Source:    source,
		HasCycles: sample.HasCycles,
		Cycles:    sample.Cycles,
	}
	if sample.HasFull {
		res.HasFull = true
		res.FullMAh = uahToMAh(sample.FullUAh)
	}
	if sample.HasDesign {
		res.HasDesign = true
		res.DesignMAh = uahToMAh(sample.DesignUAh)
	}
	if res.HasFull && res.HasDesign && res.DesignMAh > 0 {
		res.HasHealth = true
		res.HealthPct = res.FullMAh / res.DesignMAh * 100
		res.Formula = fmt.Sprintf("%.0f ÷ %.0f = %.1f%%", res.FullMAh, res.DesignMAh, res.HealthPct)
	}
	res.Advice, res.AdviceLevel = adviceFor(res)
	return res
}

func adviceFor(res HealthResult) (string, string) {
	if !res.HasHealth {
		return "已经读到部分电池数据，但还算不出健康度百分比。", "unknown"
	}
	switch {
	case res.HealthPct >= 90:
		return "健康状况很好，暂时不用换电池。", "good"
	case res.HealthPct >= 80:
		return "有正常老化，还能继续用，先观察续航即可。", "ok"
	case res.HealthPct >= 70:
		return "容量偏低，建议更换电池。", "warn"
	default:
		return "容量明显不足，建议尽快更换电池。", "bad"
	}
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}
