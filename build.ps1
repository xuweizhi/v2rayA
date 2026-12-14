$ErrorActionPreference = "Stop"

# Windows PowerShell does not throw on non-zero exit codes from native tools.
function Invoke-BuildCommand {
    param([string] $Program, [string[]] $Arguments)
    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$Program failed with exit code $LASTEXITCODE"
    }
}

$previousCgo = $env:CGO_ENABLED
$previousOutput = $env:OUTPUT_DIR
Push-Location -LiteralPath $PSScriptRoot
try {
    $version = "unstable"
    if (Test-Path -LiteralPath ".git") {
        $date = (Invoke-BuildCommand git @("log", "-1", "--format=%cd", "--date=short")) -replace "-", ""
        $count = Invoke-BuildCommand git @("rev-list", "--count", "HEAD")
        $commit = Invoke-BuildCommand git @("rev-parse", "--short", "HEAD")
        $version = "unstable-$date.r$count.$commit"
    }

    $targetOS = Invoke-BuildCommand go @("env", "GOOS")
    $targetArch = Invoke-BuildCommand go @("env", "GOARCH")
    $extension = if ($targetOS -eq "windows") { ".exe" } else { "" }
    $tags = @()
    if ($targetOS -in @("windows", "darwin", "linux") -and $targetArch -in @("amd64", "arm64")) {
        $tags = @("-tags", "tinytun")
    }

    $env:OUTPUT_DIR = Join-Path $PSScriptRoot "service/server/router/web"
    Set-Location -LiteralPath (Join-Path $PSScriptRoot "gui")
    Invoke-BuildCommand yarn @("install", "--frozen-lockfile", "--ignore-engines")
    Invoke-BuildCommand yarn @("--ignore-engines", "build")

    Set-Location -LiteralPath (Join-Path $PSScriptRoot "core")
    $env:CGO_ENABLED = "0"
    $core = Join-Path $PSScriptRoot "v2raya_core$extension"
    Invoke-BuildCommand go @("build", "-trimpath", "-ldflags", "-X main.Version=$version -s -w", "-o", $core, "./main")

    Set-Location -LiteralPath (Join-Path $PSScriptRoot "service")
    if ($targetArch -like "mips*") {
        $env:CGO_ENABLED = "1"
    }
    $service = Join-Path $PSScriptRoot "v2raya$extension"
    $flags = "-X github.com/v2rayA/v2rayA/conf.Version=$version -s -w"
    Invoke-BuildCommand go (@("build", "-trimpath") + $tags + @("-ldflags", $flags, "-o", $service))
} finally {
    $env:CGO_ENABLED = $previousCgo
    $env:OUTPUT_DIR = $previousOutput
    Pop-Location
}
