package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func findAdb() (string, error) {
	if p, err := exec.LookPath("adb"); err == nil {
		return p, nil
	}
	candidates := []string{
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Android", "Sdk", "platform-tools", "adb.exe"),
		filepath.Join(os.Getenv("ANDROID_HOME"), "platform-tools", "adb.exe"),
		filepath.Join(os.Getenv("ANDROID_SDK_ROOT"), "platform-tools", "adb.exe"),
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("找不到 adb，请先安装 Android platform-tools，并保证 adb 在 PATH 里")
}

func runAdb(ctx context.Context, serial string, args ...string) (string, error) {
	adb, err := findAdb()
	if err != nil {
		return "", err
	}
	cmdArgs := make([]string, 0, len(args)+2)
	if serial != "" {
		cmdArgs = append(cmdArgs, "-s", serial)
	}
	cmdArgs = append(cmdArgs, args...)
	cmd := exec.CommandContext(ctx, adb, cmdArgs...)
	hideWindow(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = out
		}
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("%s", msg)
	}
	return out, nil
}

func listDevices(ctx context.Context) ([]Device, error) {
	out, err := runAdb(ctx, "", "devices", "-l")
	if err != nil {
		return nil, err
	}
	var devices []Device
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "List of devices") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		d := Device{Serial: fields[0], State: fields[1]}
		for _, f := range fields[2:] {
			if strings.HasPrefix(f, "model:") {
				d.Model = strings.TrimPrefix(f, "model:")
			}
			if strings.HasPrefix(f, "product:") {
				d.Product = strings.TrimPrefix(f, "product:")
			}
		}
		d.Label = deviceLabel(d)
		devices = append(devices, d)
	}
	return devices, nil
}

func fillDeviceInfo(ctx context.Context, d Device) Device {
	if d.State != "device" {
		d.Label = deviceLabel(d)
		return d
	}
	d.Market = getProp(ctx, d.Serial, "ro.product.marketname")
	if d.Market == "" {
		d.Market = getProp(ctx, d.Serial, "ro.product.model")
	}
	if d.Model == "" {
		d.Model = getProp(ctx, d.Serial, "ro.product.model")
	}
	d.Android = getProp(ctx, d.Serial, "ro.build.version.release")
	d.HyperOS = getProp(ctx, d.Serial, "ro.mi.os.version.name")
	d.Label = deviceLabel(d)
	return d
}

func getProp(ctx context.Context, serial, key string) string {
	out, err := runAdb(ctx, serial, "shell", "getprop", key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func deviceLabel(d Device) string {
	name := d.Market
	if name == "" {
		name = d.Model
	}
	if name == "" {
		name = d.Product
	}
	if name == "" {
		name = d.Serial
	}
	if d.State != "device" {
		return fmt.Sprintf("%s (%s, %s)", name, d.Serial, d.State)
	}
	return fmt.Sprintf("%s (%s)", name, d.Serial)
}

func readLiveBattery(ctx context.Context, serial string) (LiveBattery, error) {
	out, err := runAdb(ctx, serial, "shell", "dumpsys", "battery")
	if err != nil {
		return LiveBattery{}, err
	}
	return parseLiveBattery(out), nil
}

type ProgressFunc func(msg string, pct float64)

func collectHealth(ctx context.Context, serial string, progress ProgressFunc) (HealthResult, error) {
	if progress == nil {
		progress = func(string, float64) {}
	}
	progress("正在读取设备信息...", 0.05)
	dev := fillDeviceInfo(ctx, Device{Serial: serial, State: "device"})

	progress("正在读取当前电量...", 0.10)
	live, err := readLiveBattery(ctx, serial)
	if err != nil {
		return HealthResult{}, fmt.Errorf("读取当前电池状态失败: %w", err)
	}

	progress("正在尝试直接读取健康服务...", 0.16)
	if out, err := runAdb(ctx, serial, "shell", "dumpsys", "android.hardware.health.IHealth/default"); err == nil {
		sample := parseHealthText(out)
		if sample.HasFull {
			if !sample.HasDesign {
				if stats, e := runAdb(ctx, serial, "shell", "dumpsys", "batterystats"); e == nil {
					extra := parseHealthText(stats)
					if extra.HasFull && !sample.HasFull {
						sample.FullUAh, sample.HasFull = extra.FullUAh, true
					}
				}
			}
			progress("已直接读到健康数据", 1)
			return buildResult(dev, live, sample, "Health HAL dumpsys"), nil
		}
	}

	progress("直接读取失败，正在导出 bugreport，大约需要几分钟...", 0.20)
	tmpDir, err := os.MkdirTemp("", "adb-battery-health-*")
	if err != nil {
		return HealthResult{}, err
	}
	defer os.RemoveAll(tmpDir)

	bugCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := waitDumpstateIdle(bugCtx, serial, progress); err != nil {
		return HealthResult{}, fmt.Errorf("等待手机完成上一次 bugreport 失败: %w", err)
	}
	zipPath, err := runBugreportWithProgress(bugCtx, serial, tmpDir, progress)
	if err != nil {
		return HealthResult{}, fmt.Errorf("导出 bugreport 失败: %w", err)
	}
	if err := waitDumpstateIdle(bugCtx, serial, progress); err != nil {
		return HealthResult{}, fmt.Errorf("等待 bugreport 写完失败: %w", err)
	}
	if !validZip(zipPath) {
		pulled, pullErr := pullBugreportFromDevice(bugCtx, serial, tmpDir, "")
		if pullErr != nil {
			return HealthResult{}, fmt.Errorf("bugreport 文件不完整: %w", pullErr)
		}
		zipPath = pulled
	}

	progress("正在解析 bugreport...", 0.94)
	sample, err := parseBugreportZip(zipPath)
	if err != nil {
		return HealthResult{}, err
	}
	progress("检测完成", 1)
	return buildResult(dev, live, sample, "Health HAL bugreport"), nil
}

func runBugreportWithProgress(ctx context.Context, serial, destDir string, progress ProgressFunc) (string, error) {
	adb, err := findAdb()
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, adb, "-s", serial, "bugreport", destDir)
	hideWindow(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	done := make(chan error, 1)
	go func() { done <- cmd.Run() }()

	started := time.Now()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case err := <-done:
			out := strings.TrimSpace(stdout.String() + "\n" + stderr.String())
			zipPath, findErr := findBugreportZip(destDir)
			if findErr == nil && validZip(zipPath) {
				progress("bugreport 导出完成", 0.92)
				return zipPath, nil
			}
			if pulled, pullErr := pullBugreportFromDevice(ctx, serial, destDir, out); pullErr == nil && validZip(pulled) {
				progress("bugreport 导出完成", 0.92)
				return pulled, nil
			}
			if err != nil {
				msg := out
				if msg == "" {
					msg = err.Error()
				}
				return "", fmt.Errorf("%s", msg)
			}
			return "", findErr
		case <-ticker.C:
			elapsed := time.Since(started).Seconds()
			frac := elapsed / 210
			if frac > 0.98 {
				frac = 0.98
			}
			pct := 0.20 + 0.72*frac
			progress(fmt.Sprintf("正在导出 bugreport... 已用时 %s", formatElapsed(time.Since(started))), pct)
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

func findBugreportZip(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var best string
	var bestSize int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".zip") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.Size() > bestSize {
			bestSize = info.Size()
			best = filepath.Join(dir, e.Name())
		}
	}
	if best == "" {
		return "", fmt.Errorf("本地没有找到 bugreport zip")
	}
	return best, nil
}

func pullBugreportFromDevice(ctx context.Context, serial, destDir, output string) (string, error) {
	remote := ""
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "/bugreports/") && strings.Contains(line, ".zip") {
			for _, part := range strings.Fields(line) {
				part = strings.Trim(part, "'\"")
				if strings.Contains(part, "/bugreports/") && strings.HasSuffix(part, ".zip") {
					remote = part
				}
			}
		}
	}
	if remote == "" {
		list, err := runAdb(ctx, serial, "shell", "ls", "-t", "/data/user_de/0/com.android.shell/files/bugreports")
		if err != nil {
			return "", err
		}
		for _, name := range strings.Fields(list) {
			if strings.HasPrefix(name, "bugreport-") && strings.HasSuffix(name, ".zip") {
				remote = "/data/user_de/0/com.android.shell/files/bugreports/" + name
				break
			}
		}
	}
	if remote == "" {
		return "", fmt.Errorf("手机上没有找到 bugreport zip")
	}
	local := filepath.Join(destDir, filepath.Base(remote))
	if _, err := runAdb(ctx, serial, "pull", remote, local); err != nil {
		return "", err
	}
	return local, nil
}

func waitDumpstateIdle(ctx context.Context, serial string, progress ProgressFunc) error {
	for {
		out, err := runAdb(ctx, serial, "shell", "ps", "-A")
		if err != nil {
			return err
		}
		running := false
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) > 0 && fields[len(fields)-1] == "dumpstate" {
				running = true
				break
			}
		}
		if !running {
			return nil
		}
		progress("手机还在生成 bugreport，继续等待...", 0.22)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func validZip(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	if _, err := f.Read(magic[:]); err != nil {
		return false
	}
	if magic != [4]byte{'P', 'K', 0x03, 0x04} && magic != [4]byte{'P', 'K', 0x05, 0x06} {
		return false
	}
	st, err := f.Stat()
	if err != nil || st.Size() < 1024*1024 {
		return false
	}
	return true
}

func formatElapsed(d time.Duration) string {
	sec := int(d.Seconds())
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}
