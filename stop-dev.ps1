# Authway Development Stop Script
# Stops all development services

Write-Host "🛑 Stopping Authway Development Environment..." -ForegroundColor Cyan
Write-Host ""

. (Join-Path $PSScriptRoot "scripts\dev-ports.ps1")

Write-Host "🔧 Stopping Authway backend and frontend processes..." -ForegroundColor Yellow
foreach ($port in 3000, 3001, 8080) {
    foreach ($other in Clear-AuthwayPort -Port $port -Root $PSScriptRoot) {
        Write-Host "  Left alone: $other on port $port is not Authway" -ForegroundColor Yellow
    }
}

Write-Host ""

# Stop Docker infrastructure
Write-Host "📦 Stopping Docker services..." -ForegroundColor Yellow
docker compose down

if ($LASTEXITCODE -eq 0) {
    Write-Host "✓ Docker services stopped" -ForegroundColor Green
} else {
    Write-Host "⚠️  Some Docker services may still be running" -ForegroundColor Yellow
}

Write-Host ""
Write-Host "✅ Development environment stopped" -ForegroundColor Green
Write-Host ""
