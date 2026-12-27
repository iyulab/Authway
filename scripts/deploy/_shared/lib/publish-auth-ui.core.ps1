# ============================================================
# Authway Auth UI 배포 코어 로직 (타겟 무관)
# ============================================================
# 배포 플랫폼 분기:
#   - AUTH_UI_DEPLOY_PLATFORM=azure     → Azure Static Web Apps (swa CLI)
#   - AUTH_UI_DEPLOY_PLATFORM=cloudflare → Cloudflare Pages (wrangler)
#   - 쉼표로 둘 다(cloudflare,azure) → 한 번 빌드해 두 곳에. 호스트를 옮긴 뒤
#     되돌릴 수 있게 옛 호스트를 같은 판으로 두는 동안 쓴다.
#   - 미지정 시 기본값: azure (하위 호환)
# ============================================================

param(
    [Parameter(Mandatory = $true)]
    [ValidateSet("prod", "staging")]
    [string]$Target
)

Write-Host "🚀 Authway Auth UI 배포 시작... (target=$Target)" -ForegroundColor Cyan
Write-Host ""

$LibDir = $PSScriptRoot
$SharedDir = Split-Path -Parent $LibDir
$DeployDir = Split-Path -Parent $SharedDir
$ScriptsDir = Split-Path -Parent $DeployDir
$ProjectRoot = Split-Path -Parent $ScriptsDir
$AuthUIPath = Join-Path $ProjectRoot "apps\branding\auth-ui"

if (-not (Test-Path $AuthUIPath)) {
    Write-Host "❌ Auth UI 프로젝트를 찾을 수 없습니다: $AuthUIPath" -ForegroundColor Red
    exit 1
}

. (Join-Path $SharedDir "load-env.ps1")
. (Join-Path $SharedDir "ci-gate.ps1")

try {
    $envVars = Get-DeployEnv -Target $Target
    # 빨간 CI 위에서는 배포하지 않는다(끄기: AUTHWAY_SKIP_CI_CHECK=1).
    Assert-CiNotRed -ProjectRoot (Resolve-Path (Join-Path $PSScriptRoot "..\..\..\..")).Path
} catch {
    Write-Host "❌ env 로드 실패: $_" -ForegroundColor Red
    exit 1
}

$platforms = @("$($envVars['AUTH_UI_DEPLOY_PLATFORM'])" -split ',' | ForEach-Object { $_.Trim().ToLowerInvariant() } | Where-Object { $_ })
if ($platforms.Count -eq 0) { $platforms = @('azure') }
$unknown = @($platforms | Where-Object { $_ -notin 'azure', 'cloudflare' })
if ($unknown.Count -gt 0) {
    Write-Host "❌ AUTH_UI_DEPLOY_PLATFORM 에 모르는 값: $($unknown -join ', ')" -ForegroundColor Red
    exit 1
}
Write-Host "🧭 Deploy platform: $($platforms -join ', ')" -ForegroundColor Cyan

$platformKeys = @{
    cloudflare = @('CLOUDFLARE_API_TOKEN', 'CLOUDFLARE_ACCOUNT_ID', 'CLOUDFLARE_PAGES_PROJECT_AUTH_UI')
    azure      = @('AUTH_UI_DEPLOYMENT_TOKEN')
}
try {
    Test-DeploySecrets -EnvVars $envVars -RequiredKeys @($platforms | ForEach-Object { $platformKeys[$_] })
} catch {
    Write-Host "❌ preflight 실패: $_" -ForegroundColor Red
    Write-Host "   cloudflare: 대시보드 → API Tokens / Account ID · azure: Portal → Static Web App → Manage deployment token" -ForegroundColor Gray
    exit 1
}

Write-Host "✓ 환경 변수 로드 완료" -ForegroundColor Green
Write-Host ""

try {
    Write-Host "═══════════════════════════════════════════" -ForegroundColor Cyan
    Write-Host "  📦 Auth UI 배포 ($($platforms -join ', '))" -ForegroundColor Cyan
    Write-Host "═══════════════════════════════════════════" -ForegroundColor Cyan
    Write-Host ""

    Write-Host "📂 프로젝트 경로: $AuthUIPath" -ForegroundColor Gray
    Write-Host ""

    Push-Location $AuthUIPath

    Write-Host "📝 환경 변수 설정 중..." -ForegroundColor Yellow
    $prodEnvContent = @"
VITE_API_URL=$($envVars['API_URL'])
"@
    $prodEnvContent | Out-File -FilePath ".env.production" -Encoding UTF8 -Force
    Write-Host "✓ API URL: $($envVars['API_URL'])" -ForegroundColor Green
    Write-Host ""

    Write-Host "🔨 프로젝트 빌드 중..." -ForegroundColor Yellow
    npm run build
    if ($LASTEXITCODE -ne 0) { throw "프로젝트 빌드 실패" }
    Write-Host "✓ 빌드 완료" -ForegroundColor Green
    Write-Host ""

    foreach ($platform in $platforms) {
        if ($platform -eq 'cloudflare') {
            $projectName = $envVars['CLOUDFLARE_PAGES_PROJECT_AUTH_UI']
            Write-Host "☁️  Cloudflare Pages 배포: $projectName" -ForegroundColor Yellow

            # 환경변수 주입 (wrangler가 인식)
            $env:CLOUDFLARE_API_TOKEN = $envVars['CLOUDFLARE_API_TOKEN']
            $env:CLOUDFLARE_ACCOUNT_ID = $envVars['CLOUDFLARE_ACCOUNT_ID']

            # branch 명: staging=staging, prod=main (production_branch 기준)
            $branch = if ($Target -eq 'prod') { 'main' } else { 'staging' }

            # Wrangler가 git log에서 자동 추출하는 commit-message가 Windows 콘솔
            # 코드페이지(CP949) 통과 시 UTF-8 검증 실패하는 사례가 있어 명시 주입.
            $shortHash = (git rev-parse --short HEAD).Trim()
            $deployStamp = Get-Date -Format "yyyyMMdd-HHmmss"
            $commitMessage = "$Target deploy $deployStamp ($shortHash)"

            npx --yes wrangler@latest pages deploy ./dist `
                --project-name=$projectName `
                --branch=$branch `
                --commit-hash=$shortHash `
                --commit-message="$commitMessage" `
                --commit-dirty=true

            if ($LASTEXITCODE -ne 0) { throw "Cloudflare Pages 배포 실패" }

            Write-Host ""
            Write-Host "═══════════════════════════════════════════" -ForegroundColor Green
            Write-Host "  ✅ Auth UI 배포 완료! (Cloudflare Pages)" -ForegroundColor Green
            Write-Host "═══════════════════════════════════════════" -ForegroundColor Green
            Write-Host ""
            Write-Host "🌐 URL: https://$projectName.pages.dev" -ForegroundColor Cyan
            Write-Host "🌐 AUTH_UI_URL: $($envVars['AUTH_UI_URL'])" -ForegroundColor Cyan
        }
        else {
            Write-Host "📍 Static Web App: $($envVars['STATIC_WEB_APP_AUTH_UI'])" -ForegroundColor Gray
            Write-Host "☁️  Azure Static Web App에 배포 중..." -ForegroundColor Yellow
            swa deploy ./dist `
                --env production `
                --deployment-token $envVars['AUTH_UI_DEPLOYMENT_TOKEN'] `
                --no-use-keychain

            if ($LASTEXITCODE -ne 0) { throw "Azure Static Web Apps 배포 실패" }

            Write-Host ""
            Write-Host "═══════════════════════════════════════════" -ForegroundColor Green
            Write-Host "  ✅ Auth UI 배포 완료! (Azure SWA)" -ForegroundColor Green
            Write-Host "═══════════════════════════════════════════" -ForegroundColor Green
            Write-Host ""
            Write-Host "🌐 URL: $($envVars['AUTH_UI_URL'])" -ForegroundColor Cyan

            $tempZipFiles = Get-ChildItem -Path $AuthUIPath -Filter "*-app.zip" -ErrorAction SilentlyContinue
            if ($tempZipFiles) {
                Write-Host "🧹 임시 파일 정리 중..." -ForegroundColor Yellow
                $tempZipFiles | Remove-Item -Force
                Write-Host "✓ $($tempZipFiles.Count)개 임시 파일 삭제됨" -ForegroundColor Green
            }
        }
    }

    Write-Host ""
    Pop-Location

} catch {
    Write-Host ""
    Write-Host "❌ 배포 실패: $_" -ForegroundColor Red
    Write-Host ""
    if ((Get-Location).Path -ne $LibDir) {
        Pop-Location -ErrorAction SilentlyContinue
    }
    exit 1
}
