package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

func main() {
	cli := flag.Bool("cli", false, "在终端输出检测结果")
	serial := flag.String("s", "", "指定设备序列号")
	flag.Parse()

	if *cli {
		if err := runCLI(*serial); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	runGUI()
}

func runCLI(serial string) error {
	ctx := context.Background()
	devices, err := listDevices(ctx)
	if err != nil {
		return err
	}
	if serial == "" {
		for _, d := range devices {
			if d.State == "device" {
				serial = d.Serial
				break
			}
		}
	}
	if serial == "" {
		return fmt.Errorf("没有已连接并授权的 ADB 设备")
	}
	res, err := collectHealth(ctx, serial, func(msg string, pct float64) {
		fmt.Printf("[%3.0f%%] %s\n", pct*100, msg)
	})
	if err != nil {
		return err
	}
	printResult(res)
	return nil
}

func printResult(res HealthResult) {
	fmt.Printf("设备: %s\n", res.Device.Label)
	fmt.Printf("电量: %d%%  温度: %.1f°C  电压: %d mV  状态: %s\n",
		res.Live.Level, res.Live.Temperature, res.Live.VoltageMV, res.Live.Status)
	if res.HasHealth {
		fmt.Printf("健康度: %.1f%%\n", res.HealthPct)
	}
	if res.HasFull {
		fmt.Printf("满电容量: %.0f mAh\n", res.FullMAh)
	}
	if res.HasDesign {
		fmt.Printf("设计容量: %.0f mAh\n", res.DesignMAh)
	}
	if res.HasCycles {
		fmt.Printf("循环次数: %d\n", res.Cycles)
	}
	if res.Formula != "" {
		fmt.Printf("计算: %s\n", res.Formula)
	}
	fmt.Printf("来源: %s\n", res.Source)
	fmt.Printf("建议: %s\n", res.Advice)
}

func runGUI() {
	a := app.NewWithID("local.adb.battery.health")
	if font := loadCJKFont(); font != nil {
		a.Settings().SetTheme(&cjkTheme{Theme: theme.DefaultTheme(), font: font})
	}
	w := a.NewWindow("ADB 电池健康度")
	w.Resize(fyne.NewSize(560, 680))

	deviceSelect := widget.NewSelect([]string{}, nil)
	deviceSelect.PlaceHolder = "请选择设备"
	refreshBtn := widget.NewButton("刷新设备", nil)
	checkBtn := widget.NewButton("检测健康度", nil)
	statusLabel := widget.NewLabel("先连接手机并打开 USB 调试，然后刷新设备。")
	statusLabel.Wrapping = fyne.TextWrapWord

	liveLabel := widget.NewLabel("当前状态：尚未读取")
	liveLabel.Wrapping = fyne.TextWrapWord

	healthValue := widget.NewLabel("--")
	healthValue.TextStyle = fyne.TextStyle{Bold: true}
	healthValue.Alignment = fyne.TextAlignCenter

	detailLabel := widget.NewLabel("检测完成后，这里会显示满电容量、设计容量、循环次数和计算方式。")
	detailLabel.Wrapping = fyne.TextWrapWord

	adviceLabel := widget.NewLabel("")
	adviceLabel.Wrapping = fyne.TextWrapWord

	progress := widget.NewProgressBar()
	progress.Min = 0
	progress.Max = 1
	progress.SetValue(0)
	progress.TextFormatter = func() string {
		return fmt.Sprintf("%.0f%%", progress.Value*100)
	}

	var devices []Device
	busy := false

	setBusy := func(v bool) {
		busy = v
		if v {
			refreshBtn.Disable()
			checkBtn.Disable()
			deviceSelect.Disable()
		} else {
			refreshBtn.Enable()
			checkBtn.Enable()
			deviceSelect.Enable()
		}
	}

	setProgress := func(msg string, pct float64) {
		if pct < 0 {
			pct = 0
		}
		if pct > 1 {
			pct = 1
		}
		progress.SetValue(pct)
		if msg != "" {
			statusLabel.SetText(msg)
		}
	}

	selectedSerial := func() string {
		label := deviceSelect.Selected
		for _, d := range devices {
			if d.Label == label {
				return d.Serial
			}
		}
		return ""
	}

	refreshDevices := func() {
		if busy {
			return
		}
		setBusy(true)
		setProgress("正在查找 ADB 设备...", 0.15)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			found, err := listDevices(ctx)
			if err == nil {
				for i := range found {
					found[i] = fillDeviceInfo(ctx, found[i])
				}
			}
			fyne.Do(func() {
				defer setBusy(false)
				if err != nil {
					setProgress("查找设备失败："+err.Error(), 0)
					return
				}
				devices = found
				labels := make([]string, 0, len(found))
				ready := 0
				for _, d := range found {
					labels = append(labels, d.Label)
					if d.State == "device" {
						ready++
					}
				}
				deviceSelect.Options = labels
				deviceSelect.Refresh()
				if len(labels) == 0 {
					deviceSelect.ClearSelected()
					setProgress("没有发现设备。请用数据线连接手机，并允许 USB 调试。", 0)
					liveLabel.SetText("当前状态：尚未读取")
					return
				}
				deviceSelect.SetSelected(labels[0])
				if ready == 0 {
					setProgress("发现了设备，但还没授权 USB 调试。请在手机上点允许。", 0)
					return
				}
				setProgress(fmt.Sprintf("已发现 %d 台可用设备。", ready), 0)
				serial := selectedSerial()
				go loadLive(serial, liveLabel)
			})
		}()
	}

	refreshBtn.OnTapped = refreshDevices
	deviceSelect.OnChanged = func(string) {
		serial := selectedSerial()
		if serial == "" || busy {
			return
		}
		go loadLive(serial, liveLabel)
	}

	checkBtn.OnTapped = func() {
		if busy {
			return
		}
		serial := selectedSerial()
		if serial == "" {
			statusLabel.SetText("请先选择一台已授权的设备。")
			return
		}
		setBusy(true)
		healthValue.SetText("--")
		adviceLabel.SetText("")
		detailLabel.SetText("正在检测，小米机型通常需要导出 bugreport，请稍等几分钟。")
		setProgress("开始检测...", 0.02)
		go func() {
			ctx := context.Background()
			res, err := collectHealth(ctx, serial, func(msg string, pct float64) {
				fyne.Do(func() { setProgress(msg, pct) })
			})
			fyne.Do(func() {
				defer setBusy(false)
				if err != nil {
					setProgress("检测失败："+err.Error(), 0)
					detailLabel.SetText("可以重新插拔数据线后再试一次。")
					return
				}
				liveLabel.SetText(formatLive(res.Device, res.Live))
				if res.HasHealth {
					healthValue.SetText(fmt.Sprintf("%.1f%%", res.HealthPct))
				} else {
					healthValue.SetText("--")
				}
				detailLabel.SetText(formatDetail(res))
				adviceLabel.SetText("建议：" + res.Advice)
				setProgress("检测完成。", 1)
			})
		}()
	}

	header := widget.NewLabel("读取当前 ADB 手机的满电容量和循环次数，计算电池健康度。")
	header.Wrapping = fyne.TextWrapWord

	form := container.NewBorder(nil, nil, nil, refreshBtn, deviceSelect)
	buttons := container.NewGridWithColumns(1, checkBtn)

	content := container.NewVBox(
		header,
		widget.NewSeparator(),
		widget.NewLabel("设备"),
		form,
		liveLabel,
		widget.NewSeparator(),
		buttons,
		widget.NewLabel("进度"),
		progress,
		statusLabel,
		widget.NewSeparator(),
		widget.NewLabel("电池健康度"),
		healthValue,
		detailLabel,
		adviceLabel,
	)

	w.SetContent(container.NewPadded(content))
	w.Show()
	refreshDevices()
	a.Run()
}

func loadLive(serial string, liveLabel *widget.Label) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dev := fillDeviceInfo(ctx, Device{Serial: serial, State: "device"})
	live, err := readLiveBattery(ctx, serial)
	fyne.Do(func() {
		if err != nil {
			liveLabel.SetText("当前状态：读取失败，" + err.Error())
			return
		}
		liveLabel.SetText(formatLive(dev, live))
	})
}

func formatLive(dev Device, live LiveBattery) string {
	parts := []string{dev.Label}
	if dev.Android != "" {
		parts = append(parts, "Android "+dev.Android)
	}
	if dev.HyperOS != "" {
		parts = append(parts, "HyperOS "+dev.HyperOS)
	}
	return fmt.Sprintf("%s\n当前状态：电量 %d%%，温度 %.1f°C，电压 %d mV，%s",
		strings.Join(parts, " · "), live.Level, live.Temperature, live.VoltageMV, live.Status)
}

func formatDetail(res HealthResult) string {
	lines := []string{}
	if res.HasFull {
		lines = append(lines, fmt.Sprintf("满电容量：%.0f mAh", res.FullMAh))
	}
	if res.HasDesign {
		lines = append(lines, fmt.Sprintf("设计容量：%.0f mAh", res.DesignMAh))
	}
	if res.HasCycles {
		lines = append(lines, fmt.Sprintf("循环次数：%d", res.Cycles))
	}
	if res.Formula != "" {
		lines = append(lines, "计算方式："+res.Formula)
	}
	if res.Source != "" {
		lines = append(lines, "数据来源："+res.Source)
	}
	if res.HasCycles && res.Cycles >= 800 {
		lines = append(lines, "循环次数已经比较高，容量下降会更明显。")
	}
	return strings.Join(lines, "\n")
}

type cjkTheme struct {
	fyne.Theme
	font fyne.Resource
}

func (t *cjkTheme) Font(style fyne.TextStyle) fyne.Resource {
	if style.Monospace {
		return t.Theme.Font(style)
	}
	if t.font != nil {
		return t.font
	}
	return t.Theme.Font(style)
}

func loadCJKFont() fyne.Resource {
	candidates := []string{
		`C:\Windows\Fonts\simhei.ttf`,
		`C:\Windows\Fonts\msyh.ttf`,
		`C:\Windows\Fonts\simsun.ttc`,
		`C:\Windows\Fonts\msyh.ttc`,
	}
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		return fyne.NewStaticResource(filepath.Base(p), data)
	}
	return nil
}
