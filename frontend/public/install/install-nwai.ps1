# nwai 本地执行端 · Windows 安装脚本
#
# 用法：
#   irm https://devpm.workbench.nwbd.net/install/install-nwai.ps1 | iex
#
# 做的事：
#   1. 检测 Node（>= 20），没有就装一份便携版（不需要管理员权限）
#   2. 检测 opencode（>= 2.0.30），没有就装到用户目录
#   3. 下载并解压 nwai 到 %LOCALAPPDATA%\nwbd\nwai
#   4. 把 nwai / node / opencode 加进当前用户的 PATH
#
# 可重复执行，已有组件不会重复安装。

param(
    [string]$Platform = "https://devpm.workbench.nwbd.net",
    [string]$NodeVersion = "v22.14.0",
    [string]$OpenCodeVersion = "2.0.30"
)

$ErrorActionPreference = "Stop"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$Root = Join-Path $env:LOCALAPPDATA "nwbd"
$Runtime = Join-Path $Root "runtime"
$NodeDir = Join-Path $Runtime "node"
$OpenCodeDir = Join-Path $Runtime "opencode"
$InstallDir = Join-Path $Root "nwai"
$BinDir = Join-Path $InstallDir "bin"

function Write-Step($text) { Write-Host "· $text" -ForegroundColor Cyan }
function Write-Ok($text) { Write-Host "✓ $text" -ForegroundColor Green }
function Write-Warn2($text) { Write-Host "! $text" -ForegroundColor Yellow }

function Get-NodeVersion($exe) {
    try {
        $raw = & $exe -v 2>$null
        if ($LASTEXITCODE -ne 0) { return "" }
        return ($raw -replace '^v', '').Trim()
    } catch { return "" }
}

function Test-VersionAtLeast($version, $min) {
    if (-not $version) { return $false }
    try { return ([version]$version) -ge ([version]$min) } catch { return $false }
}

New-Item -ItemType Directory -Force -Path $Runtime | Out-Null
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null

# ---------- 1. Node ----------
$nodeExe = $null
$localNode = Get-Command node -ErrorAction SilentlyContinue
if ($localNode) {
    $version = Get-NodeVersion $localNode.Source
    if (Test-VersionAtLeast $version "20.0.0") {
        $nodeExe = $localNode.Source
        Write-Ok "已检测到 Node $version"
    } else {
        Write-Warn2 "本机 Node 版本过旧（$version），将使用便携版"
    }
}
if (-not $nodeExe) {
    $portable = Join-Path $NodeDir "node.exe"
    if (Test-Path $portable) {
        $version = Get-NodeVersion $portable
        if (Test-VersionAtLeast $version "20.0.0") {
            $nodeExe = $portable
            Write-Ok "已检测到便携版 Node $version"
        }
    }
}
if (-not $nodeExe) {
    $url = "https://npmmirror.com/mirrors/node/$NodeVersion/node-$NodeVersion-win-x64.zip"
    $zip = Join-Path $env:TEMP "nwai-node.zip"
    Write-Step "下载 Node $NodeVersion…"
    Invoke-WebRequest -Uri $url -OutFile $zip -UseBasicParsing
    $tmp = Join-Path $env:TEMP "nwai-node-extract"
    if (Test-Path $tmp) { Remove-Item $tmp -Recurse -Force }
    if (Get-Command tar -ErrorAction SilentlyContinue) {
        New-Item -ItemType Directory -Force -Path $tmp | Out-Null
        tar -xf $zip -C $tmp
    } else {
        Expand-Archive -Path $zip -DestinationPath $tmp -Force
    }
    $inner = Get-ChildItem $tmp -Directory | Select-Object -First 1
    if (Test-Path $NodeDir) { Remove-Item $NodeDir -Recurse -Force }
    Move-Item $inner.FullName $NodeDir
    Remove-Item $zip, $tmp -Recurse -Force -ErrorAction SilentlyContinue
    $nodeExe = Join-Path $NodeDir "node.exe"
    Write-Ok "已安装便携版 Node 到 $NodeDir"
}

# ---------- 2. opencode ----------
$oc = Get-Command opencode -ErrorAction SilentlyContinue
if ($oc) {
    Write-Ok "已检测到 opencode：$($oc.Source)"
} else {
    $ocCmd = Join-Path $OpenCodeDir "node_modules\.bin\opencode.cmd"
    if (Test-Path $ocCmd) {
        Write-Ok "已检测到本地 opencode：$ocCmd"
    } else {
        Write-Step "安装 opencode $OpenCodeVersion…"
        $npmCli = Join-Path $NodeDir "node_modules\npm\bin\npm-cli.js"
        if (-not (Test-Path $npmCli)) {
            $npmCli = Join-Path (Split-Path $nodeExe) "node_modules\npm\bin\npm-cli.js"
        }
        if (-not (Test-Path $npmCli)) {
            throw "找不到 npm，请先手动安装 Node.js 20+ 后重试"
        }
        New-Item -ItemType Directory -Force -Path $OpenCodeDir | Out-Null
        & $nodeExe $npmCli install --prefix $OpenCodeDir "@opencode/cli@$OpenCodeVersion" --no-fund --no-audit
        if ($LASTEXITCODE -ne 0) { throw "opencode 安装失败" }
        Write-Ok "已安装 opencode 到 $OpenCodeDir"
    }
}

# ---------- 3. nwai ----------
$pkgUrl = "$Platform/install/nwai-windows.zip"
$pkgZip = Join-Path $env:TEMP "nwai-windows.zip"
Write-Step "下载 nwai…"
Invoke-WebRequest -Uri $pkgUrl -OutFile $pkgZip -UseBasicParsing
if (Test-Path $InstallDir) {
    Get-ChildItem $InstallDir -Exclude "config.local" | Remove-Item -Recurse -Force
}
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
if (Get-Command tar -ErrorAction SilentlyContinue) {
    tar -xf $pkgZip -C $InstallDir
} else {
    Expand-Archive -Path $pkgZip -DestinationPath $InstallDir -Force
}
Remove-Item $pkgZip -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force -Path $BinDir | Out-Null

$cmdPath = Join-Path $BinDir "nwai.cmd"
$entry = Join-Path $BinDir "nwai.mjs"
if (-not (Test-Path $entry)) { $entry = Join-Path $InstallDir "bin\nwai.mjs" }
@"
@echo off
"$nodeExe" "%~dp0nwai.mjs" %*
"@ | Set-Content -Path $cmdPath -Encoding ASCII

# MCP 主入口：Agent 直接启动这个 shim，不需要用户手动执行 nwai 命令
$mcpCmdPath = Join-Path $BinDir "nwbd-mcp.cmd"
$mcpEntry = Join-Path $BinDir "nwbd-mcp.mjs"
if (-not (Test-Path $mcpEntry)) { $mcpEntry = Join-Path $InstallDir "bin\nwbd-mcp.mjs" }
@"
@echo off
"$nodeExe" "%~dp0nwbd-mcp.mjs" %*
"@ | Set-Content -Path $mcpCmdPath -Encoding ASCII
Write-Ok "已安装 nwai 与 nwbd-mcp 到 $InstallDir"

# ---------- 4. PATH ----------
$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (-not $userPath) { $userPath = "" }
$entries = @($BinDir, (Join-Path $OpenCodeDir "node_modules\.bin")) + @($NodeDir)
$changed = $false
foreach ($entry in $entries) {
    if (-not $entry -or -not (Test-Path $entry)) { continue }
    if ($userPath -split ';' -contains $entry) { continue }
    $userPath = if ($userPath.Trim()) { "$userPath;$entry" } else { $entry }
    $changed = $true
}
if ($changed) {
    [Environment]::SetEnvironmentVariable("Path", $userPath, "User")
    Write-Ok "已把 nwai 加入用户 PATH（新开终端生效）"
}
$env:Path = "$BinDir;$env:Path"

# 预置平台地址，之后直接 nwai login 即可
$cfgDir = Join-Path $env:USERPROFILE ".nwai"
$cfgFile = Join-Path $cfgDir "config.json"
if (-not (Test-Path $cfgFile)) {
    New-Item -ItemType Directory -Force -Path $cfgDir | Out-Null
    $cfg = '{"platform":"' + $Platform + '","token":"","user":null,"model":null,"projects":{}}'
    [IO.File]::WriteAllText($cfgFile, $cfg, [Text.UTF8Encoding]::new($false))
    Write-Ok "已写入平台地址：$Platform"
}

Write-Host ""
Write-Host "安装完成。" -ForegroundColor Green
Write-Host "下一步："
Write-Host "  1. 重新打开一个终端（让 PATH 生效）"
Write-Host "  2. 打开平台「用户信息 → Agent 接入」，复制连接清单给你的 MCP Agent"
Write-Host "  3. Agent 会启动 nwbd-mcp，首次使用按提示完成浏览器授权"
Write-Host ""
Write-Host "命令行方式（可选，仍兼容旧用法）："
Write-Host "  nwai login"
Write-Host "  nwai project --code <项目编号> --repo <本地仓库路径>"
Write-Host ""
Write-Host "如果 npm 是第一次安装，可能需要先执行：nwai update"
