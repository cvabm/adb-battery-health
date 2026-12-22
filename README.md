# ADB 电池健康度

用 Go 写的 Windows 小工具，读取当前 ADB 手机的满电容量、设计容量和循环次数，计算电池健康度。

## 运行

先保证手机已打开 USB 调试，并且 `adb devices` 能看到 `device`。

```bash
go run .
```

也可以先编译。这台电脑默认的 gcc 太旧，编译 GUI 时请用：

```bash
build.bat
```

终端模式：

```bash
go run . -cli
```

## 计算方式

健康度 = 当前满电容量 ÷ 出厂设计容量。

这两个数优先从 `android.hardware.health.IHealth/default` 读取。如果手机不让直接 dump，工具会自动导出 bugreport 再解析。小米机型通常要走这一步，大约需要几分钟。
