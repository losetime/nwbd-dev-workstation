<#
.SYNOPSIS
  Convert Overall Technical Proposal Markdown to Word (.docx).

.DESCRIPTION
  Uses pandoc to convert the filled proposal Markdown to .docx.
  Supports a custom style template (reference-doc) and resolves image paths.

.PARAMETER InputFile
  Path to the input .md file (required).

.PARAMETER OutputFile
  Path to the output .docx file (optional, defaults to same name as input).

.PARAMETER ReferenceDoc
  Path to a .docx style template (optional).

.EXAMPLE
  .\md-to-docx.ps1 -InputFile "D:\proj\proposal.md"
  .\md-to-docx.ps1 -InputFile ".\proposal.md" -ReferenceDoc ".\reference.docx"
#>

param(
    [Parameter(Mandatory = $true)]
    [string]$InputFile,

    [Parameter(Mandatory = $false)]
    [string]$OutputFile,

    [Parameter(Mandatory = $false)]
    [string]$ReferenceDoc
)

# 1. Check pandoc
if (-not (Get-Command pandoc -ErrorAction SilentlyContinue)) {
    Write-Error "pandoc not found. Install: winget install --id JohnMacFarlane.Pandoc or visit https://pandoc.org/installing.html"
    exit 1
}

# 2. Check input file
if (-not (Test-Path $InputFile)) {
    Write-Error "Input file not found: $InputFile"
    exit 1
}

# 3. Determine output path
if (-not $OutputFile) {
    $OutputFile = [System.IO.Path]::ChangeExtension($InputFile, ".docx")
}

# 4. Switch to input file directory so relative image paths resolve
$workDir = Split-Path -Parent $InputFile
$inputName = Split-Path -Leaf $InputFile
Push-Location $workDir

try {
    # 5. Build pandoc arguments
    $pandocArgs = @(
        "-f", "markdown",
        "-t", "docx",
        "-o", $OutputFile
    )

    if ($ReferenceDoc -and (Test-Path $ReferenceDoc)) {
        $pandocArgs += @("--reference-doc", $ReferenceDoc)
        Write-Host "Using style template: $ReferenceDoc" -ForegroundColor Cyan
    }

    # 6. Run conversion (merge stderr to stdout so pandoc warnings don't abort PowerShell)
    Write-Host "Converting: $inputName -> $OutputFile" -ForegroundColor Yellow
    $null = & pandoc @pandocArgs $inputName 2>&1

    if (Test-Path $OutputFile) {
        $size = (Get-Item $OutputFile).Length
        Write-Host ("Done: {0} ({1} bytes)" -f $OutputFile, $size) -ForegroundColor Green
        Write-Host "Note: image placeholders need to be filled manually in Word." -ForegroundColor DarkGray
    } else {
        Write-Error "pandoc conversion failed (output not created)"
        exit 1
    }
} finally {
    Pop-Location
}
