# What start-dev.ps1 and stop-dev.ps1 know about who holds a port. Dot-source it.

# Tells whether a process is one of this repository's development servers.
function Test-AuthwayProcess {
    param([int]$ProcessId, [string]$Root)

    $process = Get-CimInstance Win32_Process -Filter "ProcessId = $ProcessId" -ErrorAction SilentlyContinue
    if (-not $process) { return $false }
    # The Vite servers carry the repository's path.
    if ($process.CommandLine -and $process.CommandLine.Contains("$Root\")) { return $true }
    # `go run ./cmd/` runs a binary from Go's build or cache directory; the binary names its module.
    if ($process.ExecutablePath -notmatch '\\go-build') { return $false }
    return [bool]((& go version -m $process.ExecutablePath 2>$null) -match '^\s+mod\s+authway\s')
}

# Stops this repository's server on a port. Returns what still holds the port: a
# program that is not ours is named and left alone.
function Clear-AuthwayPort {
    param([int]$Port, [string]$Root)

    $owners = Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue | Select-Object -ExpandProperty OwningProcess -Unique
    foreach ($owner in $owners) {
        $name = (Get-Process -Id $owner -ErrorAction SilentlyContinue).ProcessName
        if (Test-AuthwayProcess -ProcessId $owner -Root $Root) {
            Write-Host "  Stopping $name (PID: $owner) on port $Port" -ForegroundColor Gray
            Stop-Process -Id $owner -Force -ErrorAction SilentlyContinue
        } else {
            "$name (PID: $owner)"
        }
    }
}
