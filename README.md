# ADB 电池健康度

用 Go 写的 Windows 小工具，读取当前 ADB 手机的满电容量、设计容量和循环次数，计算电池健康度。

## 下载

编译好的可执行文件在 [Releases](https://github.com/cvabm/adb-battery-health/releases)，提供单文件 exe 和 zip 包。

推送 `v*` 标签后，GitHub Actions 会自动编译并上传到对应 Release。

## 运行

先保证手机已打开 USB 调试，并且 `adb devices` 能看到 `device`。

```bash
go run .
```

终端模式：

```bash
go run . -cli
```

## 编译

GUI 需要 CGO，请准备 MinGW-w64 的 gcc（如 MSYS2），gcc 太旧可能编不过：

```bash
build.bat
```

`build.bat` 会优先使用常见 MSYS2 路径里的 gcc（`C:\msys64\mingw64\bin`、`E:\msys64\mingw64\bin`），都不存在时才用 `PATH` 里的 gcc。

## 计算方式

健康度 = 当前满电容量 ÷ 出厂设计容量。

这两个数优先从 `android.hardware.health.IHealth/default` 读取。如果手机不让直接 dump，工具会自动导出 bugreport 再解析。小米机型通常要走这一步，大约需要几分钟。

## 许可证

[MIT](LICENSE)
