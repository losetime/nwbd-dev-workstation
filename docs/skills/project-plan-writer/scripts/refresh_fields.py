# -*- coding: utf-8 -*-
"""
Word COM 刷新 docx 的目录域、域、分页。
前提：本机有 Microsoft Word（通过 PowerShell COM 调用）。
用法：python refresh_fields.py <docx路径>
"""
import sys
import os
import subprocess

# 沙箱是 Linux，没有 Microsoft Word；直接跳过，目录/页码不刷新不影响平台解析。
if sys.platform != "win32":
    print("非 Windows 环境，跳过目录/域刷新（沙箱不需要）")
    sys.exit(0)


def refresh(input_path: str) -> bool:
    abs_path = os.path.abspath(input_path)
    if not os.path.exists(abs_path):
        print(f"文件不存在: {abs_path}")
        return False

    ps = f"""
$ErrorActionPreference = 'Stop'
# 先释放可能占用文件的 Word 进程
Stop-Process -Name WINWORD -Force -ErrorAction SilentlyContinue
Start-Sleep -Milliseconds 800
$path = "{abs_path}"
$w = New-Object -ComObject Word.Application
$w.Visible = $false
$w.DisplayAlerts = 0
try {{
  $doc = $w.Documents.Open($path, $false, $false)
  foreach ($t in $doc.TablesOfContents) {{ $t.Update() | Out-Null }}
  $doc.Fields.Update() | Out-Null
  # 页眉页脚内的域需单独更新（文本框中的域 Fields.Update 不覆盖）
  foreach ($s in $doc.Sections) {{
    for ($i = 1; $i -le 3; $i++) {{
      try {{ $ft = $s.Footers.Item($i); if ($ft.Range.Fields.Count -gt 0) {{ $ft.Range.Fields.Update() | Out-Null }} }} catch {{}}
      try {{ $hd = $s.Headers.Item($i); if ($hd.Range.Fields.Count -gt 0) {{ $hd.Range.Fields.Update() | Out-Null }} }} catch {{}}
    }}
  }}
  $doc.Repaginate()
  $doc.Save()
  Write-Host ("页数: " + $doc.ComputeStatistics(2))
  foreach ($s in $doc.Sections) {{
    $ft = $s.Footers.Item(1)
    if ($ft.Range.Fields.Count -gt 0) {{ Write-Host ("页脚: " + $ft.Range.Text.Trim()) }}
  }}
  $doc.Close(0)
}} catch {{
  Write-Error ("刷新失败: " + $_.Exception.Message)
  exit 1
}} finally {{
  $w.Quit()
  [System.Runtime.InteropServices.Marshal]::ReleaseComObject($w) | Out-Null
}}
"""
    result = subprocess.run(
        ["powershell", "-Command", ps],
        capture_output=True, text=True, timeout=120,
    )
    if result.returncode != 0:
        print("Word COM 刷新失败")
        print(result.stderr)
        return False
    print(result.stdout.strip())
    return True


if __name__ == "__main__":
    if len(sys.argv) < 2:
        print("用法: python refresh_fields.py <docx路径>")
        sys.exit(1)
    ok = refresh(sys.argv[1])
    sys.exit(0 if ok else 1)
