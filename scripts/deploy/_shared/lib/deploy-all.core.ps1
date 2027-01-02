# ============================================================
# Authway 전체 배포 코어 로직 (타겟 무관)
# ============================================================
# 순서: 화면(로그인·콘솔) → API → (고르면) 인가 서버 → (고르면) 소개 사이트 → 배포된 것 걷기.
# 화면이 먼저다 — 새 API 가 보내는 화면이 그때 이미 있어야 한다.
# 하나가 실패하면 거기서 멈춘다: 나머지는 그 앞의 것에 기대어 지어졌다.
# 인가 서버는 기본에 들지 않는다 — configs/hydra.shared.env 가 바뀐 때만 고른다.
# 앞서 확인한 이미지를 그대로 올리려면 -ImageTag 를 준다(빌드하지 않음).
# 내부적으로 publish-*.core.ps1 들을 -Target 전달하여 호출.
# ============================================================

param(
    [Parameter(Mandatory = $true)]
    [ValidateSet("prod", "staging")]
    [string]$Target,

    [string]$ImageTag = "",
    [switch]$SkipHealthCheck,
    [string[]]$Services = @("auth-ui", "admin", "api")
)

$Known = @("auth-ui", "admin", "api", "hydra", "landing")
# pwsh -File 은 «a,b» 를 한 글자열로 넘긴다.
$Services = @($Services | ForEach-Object { $_ -split ',' } | ForEach-Object { $_.Trim() } | Where-Object { $_ })
$Unknown = @($Services | Where-Object { $_ -notin $Known })
if ($Unknown.Count -gt 0 -or $Services.Count -eq 0) {
    Write-Host "❌ 모르는 서비스: $($Unknown -join ', ') — 고를 수 있는 것: $($Known -join ', ')" -ForegroundColor Red
    exit 2
}
if ($Services -contains "landing" -and $Target -ne "prod") {
    Write-Host "❌ 소개 사이트는 prod 에만 있습니다" -ForegroundColor Red
    exit 2
}

Write-Host ""
Write-Host "═══════════════════════════════════════════" -ForegroundColor Cyan
Write-Host "  🚀 Authway 전체 배포 시작 (target=$Target)" -ForegroundColor Cyan
Write-Host "═══════════════════════════════════════════" -ForegroundColor Cyan
Write-Host ""

$LibDir = $PSScriptRoot
$SharedDir = Split-Path -Parent $LibDir
$StartTime = Get-Date

. (Join-Path $SharedDir "load-env.ps1")

try {
    $envVars = Get-DeployEnv -Target $Target
} catch {
    Write-Host "❌ env 로드 실패: $_" -ForegroundColor Red
    exit 1
}

$deploymentResults = @{}
$totalServices = $Services.Count
$successCount = 0
$failCount = 0

function Deploy-Service {
    param(
        [string]$ServiceName,
        [string]$ScriptPath,
        [hashtable]$Params = @{}
    )

    Write-Host ""
    Write-Host "═══════════════════════════════════════════" -ForegroundColor Yellow
    Write-Host "  📦 $ServiceName 배포 중... ($($successCount + $failCount + 1)/$totalServices)" -ForegroundColor Yellow
    Write-Host "═══════════════════════════════════════════" -ForegroundColor Yellow
    Write-Host ""

    $serviceStart = Get-Date

    try {
        # splat core script with -Target + pass-through params
        $invokeParams = @{ Target = $Target }
        foreach ($k in $Params.Keys) { $invokeParams[$k] = $Params[$k] }
        & $ScriptPath @invokeParams | Out-Host

        if ($LASTEXITCODE -eq 0) {
            $duration = [math]::Round(((Get-Date) - $serviceStart).TotalSeconds, 1)
            Write-Host "✅ $ServiceName 배포 완료! (소요시간: $duration 초)" -ForegroundColor Green
            $script:successCount++
            $deploymentResults[$ServiceName] = @{
                Status = "Success"
                Duration = $duration
            }
            return $true
        } else {
            throw "배포 스크립트 실행 실패 (exit=$LASTEXITCODE)"
        }
    } catch {
        $duration = [math]::Round(((Get-Date) - $serviceStart).TotalSeconds, 1)
        Write-Host ""
        Write-Host "❌ $ServiceName 배포 실패: $_" -ForegroundColor Red
        $script:failCount++
        $deploymentResults[$ServiceName] = @{
            Status = "Failed"
            Duration = $duration
            Error = $_.ToString()
        }
        return $false
    }
}

function Test-HealthEndpoint {
    param([string]$Name, [string]$Url, [int]$Attempts = 3, [int]$TimeoutSec = 30)
    # Retries because the first request after a container image swap pays the
    # cold start. A single 10s attempt reported Hydra as down on 2026-07-20 while
    # discovery in fact answered 200 in ~5.5s moments later — a false failure in
    # a checklist is worse than a slow check.
    Write-Host "  🔍 $Name 헬스 체크: " -NoNewline -ForegroundColor Yellow
    $lastError = $null
    for ($i = 1; $i -le $Attempts; $i++) {
        try {
            $response = Invoke-WebRequest -Uri $Url -Method Get -TimeoutSec $TimeoutSec -UseBasicParsing
            if ($response.StatusCode -eq 200) {
                if ($i -gt 1) {
                    Write-Host "✓ (시도 $i/$Attempts)" -ForegroundColor Green
                } else {
                    Write-Host "✓" -ForegroundColor Green
                }
                return $true
            }
            $lastError = "Status: $($response.StatusCode)"
        } catch {
            $lastError = $_
        }
        if ($i -lt $Attempts) { Start-Sleep -Seconds 10 }
    }
    Write-Host "❌ ($Attempts회 시도 실패 — $lastError)" -ForegroundColor Red
    return $false
}

function Test-AdminAuthSmoke {
    param([string]$ApiUrl)
    Write-Host "  🔒 Central API adminAuth smoke: " -NoNewline -ForegroundColor Yellow
    $endpoints = @(
        @{Method='GET';  Path='/api/v1/clients'},
        @{Method='GET';  Path='/api/v1/users'},
        @{Method='PUT';  Path='/api/v1/clients/00000000-0000-0000-0000-000000000000'; Body='{}'},
        @{Method='POST'; Path='/api/v1/clients/00000000-0000-0000-0000-000000000000/regenerate-secret'}
    )
    $failed = @()
    foreach ($ep in $endpoints) {
        try {
            $params = @{
                Uri = "$ApiUrl$($ep.Path)"
                Method = $ep.Method
                TimeoutSec = 10
                SkipHttpErrorCheck = $true
                ErrorAction = 'Stop'
            }
            if ($ep.Body) { $params.Body = $ep.Body; $params.ContentType = 'application/json' }
            $resp = Invoke-WebRequest @params
            $code = [int]$resp.StatusCode
        } catch {
            $code = 0
            if ($_.Exception.Response) { $code = [int]$_.Exception.Response.StatusCode }
        }
        if ($code -ne 401 -and $code -ne 503) {
            $failed += "$($ep.Method) $($ep.Path)=$code"
        }
    }
    if ($failed.Count -eq 0) {
        Write-Host "✓ (모든 admin 라우트 401/503)" -ForegroundColor Green
        return $true
    } else {
        Write-Host "❌ ($($failed -join ', '))" -ForegroundColor Red
        return $false
    }
}

try {
    # ============================================================
    # 0. DB 마이그레이션 — Go startup migrator가 자동 처리
    # ============================================================
    # 마이그레이션은 API 컨테이너 기동 시 Go migrate.go가 자동 실행한다.
    # 적용 결과 확인: <target>/check-migration-status.ps1
    Write-Host ""
    Write-Host "ℹ️  DB 마이그레이션: Go startup migrator가 API 기동 시 자동 처리합니다." -ForegroundColor Cyan
    Write-Host ""

    # ============================================================
    # 1. 배포 — 정해진 순서로, 실패하면 멈춤
    # ============================================================
    $apiParams = @{}
    if ($ImageTag) { $apiParams["ImageTag"] = $ImageTag; $apiParams["SkipBuild"] = $true }
    $steps = @(
        @{ Service = "auth-ui"; Name = "Auth UI"; Script = "publish-auth-ui.core.ps1"; Params = @{} },
        @{ Service = "admin"; Name = "Admin Dashboard"; Script = "publish-admin.core.ps1"; Params = @{} },
        @{ Service = "api"; Name = "Central API"; Script = "publish-api.core.ps1"; Params = $apiParams },
        @{ Service = "hydra"; Name = "Hydra (OAuth Server)"; Script = "publish-hydra.core.ps1"; Params = @{} },
        @{ Service = "landing"; Name = "Landing"; Script = "publish-landing.core.ps1"; Params = @{} }
    )
    foreach ($step in $steps) {
        if ($Services -notcontains $step.Service) { continue }
        $done = Deploy-Service -ServiceName $step.Name -ScriptPath (Join-Path $LibDir $step.Script) -Params $step.Params
        if (-not $done) { break }
    }

    # ============================================================
    # 2. Hydra 클라이언트 동기화
    # ============================================================
    if ($Services -contains "api" -and $deploymentResults["Central API"].Status -eq "Success") {
        Write-Host ""
        Write-Host "═══════════════════════════════════════════" -ForegroundColor Magenta
        Write-Host "  🔄 Hydra 클라이언트 동기화" -ForegroundColor Magenta
        Write-Host "═══════════════════════════════════════════" -ForegroundColor Magenta
        Write-Host ""
        Write-Host "⏳ API 서버 시작 대기 (15초)..." -ForegroundColor Yellow
        Start-Sleep -Seconds 15

        # Read only, and before the sync: the clients whose record at the
        # authorization server differs from Authway's. The sync below writes
        # every client's whole registration, so these are the values it is
        # about to overwrite — printed while they can still be read.
        try {
            $driftHeaders = @{ Authorization = "Bearer $($envVars['ADMIN_API_KEY'])" }
            $drift = Invoke-RestMethod -Uri "$($envVars['API_URL'])/api/v1/clients/engine-drift" -Method Get -Headers $driftHeaders -TimeoutSec 120
            if ($drift.clients.Count -eq 0) {
                Write-Host "✅ 엔진 기록 = 등록부 (어긋난 클라이언트 0)" -ForegroundColor Green
            } else {
                Write-Host "⚠️  엔진 기록이 등록부와 다른 클라이언트 $($drift.clients.Count) 개 — 아래 동기화가 Authway 값으로 덮어씀(주인에게 알릴 것):" -ForegroundColor Yellow
                foreach ($d in $drift.clients) {
                    $what = if ($d.missing) { "엔진에 없음" } elseif ($d.deleted) { "삭제됐는데 엔진에 남음 — 토큰을 받을 수 있음, 동기화가 지움" } else { ($d.fields | ForEach-Object { $_.name }) -join ", " }
                    Write-Host "   - $($d.client_id): $what" -ForegroundColor Yellow
                }
            }
        } catch {
            Write-Host "⚠️  엔진 기록 대조 실패(읽기 전용 — 배포에는 영향 없음): $_" -ForegroundColor Yellow
        }

        try {
            $syncUrl = "$($envVars['API_URL'])/api/v1/clients/sync-hydra"
            Write-Host "📡 동기화 요청: $syncUrl" -ForegroundColor Gray

            # sync-hydra is an admin route. Without this header it answers
            # "No authorization token provided" and the step fails on every
            # deploy — which is exactly what it did, silently, from the release
            # that put admin routes behind ADMIN_API_KEY until 2026-07-20.
            $syncHeaders = @{ Authorization = "Bearer $($envVars['ADMIN_API_KEY'])" }
            $syncResponse = Invoke-RestMethod -Uri $syncUrl -Method Post -ContentType "application/json" -Headers $syncHeaders -TimeoutSec 60

            Write-Host ""
            Write-Host "✅ Hydra 동기화 완료!" -ForegroundColor Green
            Write-Host "   - 동기화 성공: $($syncResponse.synced) 클라이언트" -ForegroundColor Gray
            Write-Host "   - 동기화 실패: $($syncResponse.failed) 클라이언트" -ForegroundColor Gray
            Write-Host ""

        } catch {
            Write-Host ""
            Write-Host "⚠️  Hydra 동기화 실패 (수동으로 실행 가능): $_" -ForegroundColor Yellow
            Write-Host "   curl -X POST -H `"Authorization: Bearer `$ADMIN_API_KEY`" $syncUrl" -ForegroundColor Gray
            Write-Host ""
        }
        Write-Host ""
    }

    # ============================================================
    # 3. 헬스 체크
    # ============================================================
    if (-not $SkipHealthCheck -and $successCount -gt 0) {
        Write-Host ""
        Write-Host "═══════════════════════════════════════════" -ForegroundColor Cyan
        Write-Host "  🏥 헬스 체크 수행" -ForegroundColor Cyan
        Write-Host "═══════════════════════════════════════════" -ForegroundColor Cyan
        Write-Host ""
        Write-Host "⏳ Container Apps가 시작될 때까지 30초 대기..." -ForegroundColor Yellow
        Start-Sleep -Seconds 30
        Write-Host ""

        $healthResults = @()

        if ($Services -contains "hydra") {
            $healthResults += Test-HealthEndpoint `
                -Name "Hydra OIDC" `
                -Url "$($envVars['HYDRA_ISSUER'])/.well-known/openid-configuration"
        }

        if ($Services -contains "api") {
            $healthResults += Test-HealthEndpoint -Name "Central API" -Url "$($envVars['API_URL'])/health"
            $healthResults += Test-AdminAuthSmoke -ApiUrl $envVars['API_URL']
        }

        if ($Services -contains "admin") {
            $healthResults += Test-HealthEndpoint -Name "Admin Dashboard" -Url $envVars['ADMIN_URL']
        }

        if ($Services -contains "auth-ui") {
            $healthResults += Test-HealthEndpoint -Name "Auth UI" -Url $envVars['AUTH_UI_URL']
        }

        $healthyCount = ($healthResults | Where-Object { $_ -eq $true }).Count
        Write-Host ""
        Write-Host "  헬스 체크 결과: $healthyCount/$($healthResults.Count) 정상" -ForegroundColor $(if ($healthyCount -eq $healthResults.Count) { "Green" } else { "Yellow" })
    }

    # ============================================================
    # 4. 배포 smoke — audit_logs 자동 검증 (staging/prod 공통)
    # ============================================================
    if (-not $SkipHealthCheck -and $successCount -gt 0 -and ($Services -contains "api")) {
        Write-Host ""
        Write-Host "═══════════════════════════════════════════" -ForegroundColor Cyan
        Write-Host "  🧾 Audit 로그 smoke" -ForegroundColor Cyan
        Write-Host "═══════════════════════════════════════════" -ForegroundColor Cyan
        Write-Host ""

        $smokeAuditPath = Join-Path $SharedDir "smoke-audit.ps1"
        if (Test-Path $smokeAuditPath) {
            & $smokeAuditPath -Target $Target -WindowMinutes 10
            if ($LASTEXITCODE -ne 0) {
                Write-Host "⚠️  audit smoke 실패 — audit 배선 회귀 의심" -ForegroundColor Yellow
            }
        } else {
            Write-Host "⏭️  smoke-audit.ps1 미존재 — 건너뜀" -ForegroundColor Gray
        }
    }

    # ============================================================
    # 5. 배포된 것을 앱처럼 걷기 — DB 접근 없이(verify/verify-deployment.mjs)
    # ============================================================
    if (-not $SkipHealthCheck -and $failCount -eq 0) {
        Write-Host ""
        Write-Host "  🚶 배포된 것 걷기" -ForegroundColor Cyan
        $walkStart = Get-Date
        & node (Join-Path (Split-Path -Parent $SharedDir) "verify/verify-deployment.mjs") $Target | Out-Host
        $walked = $LASTEXITCODE -eq 0
        $deploymentResults["Walk"] = @{
            Status = $(if ($walked) { "Success" } else { "Failed" })
            Duration = [math]::Round(((Get-Date) - $walkStart).TotalSeconds, 1)
        }
        if (-not $walked) { $failCount++ }
    }

    # ============================================================
    # 6. 요약
    # ============================================================
    $totalDuration = [math]::Round(((Get-Date) - $StartTime).TotalMinutes, 1)

    Write-Host ""
    Write-Host "═══════════════════════════════════════════" -ForegroundColor $(if ($failCount -eq 0) { "Green" } else { "Yellow" })
    Write-Host "  📊 배포 완료 요약 (target=$Target)" -ForegroundColor $(if ($failCount -eq 0) { "Green" } else { "Yellow" })
    Write-Host "═══════════════════════════════════════════" -ForegroundColor $(if ($failCount -eq 0) { "Green" } else { "Yellow" })
    Write-Host ""
    Write-Host "  총 배포 시간: $totalDuration 분" -ForegroundColor White
    Write-Host "  성공: $successCount / 실패: $failCount / 전체: $totalServices" -ForegroundColor White
    Write-Host ""

    Write-Host "  📦 서비스별 결과:" -ForegroundColor Cyan
    foreach ($service in $deploymentResults.Keys) {
        $result = $deploymentResults[$service]
        $statusIcon = if ($result.Status -eq "Success") { "✅" } else { "❌" }
        $statusColor = if ($result.Status -eq "Success") { "Green" } else { "Red" }
        Write-Host "    $statusIcon $service : " -NoNewline -ForegroundColor $statusColor
        Write-Host "$($result.Status) ($($result.Duration)초)" -ForegroundColor Gray
        if ($result.Error) {
            Write-Host "       오류: $($result.Error)" -ForegroundColor Red
        }
    }

    Write-Host ""
    Write-Host "  🌐 서비스 URL:" -ForegroundColor Cyan
    Write-Host "    - Admin Dashboard: $($envVars['ADMIN_URL'])" -ForegroundColor Gray
    Write-Host "    - Auth UI: $($envVars['AUTH_UI_URL'])" -ForegroundColor Gray
    Write-Host "    - Hydra (OAuth): $($envVars['HYDRA_ISSUER'])" -ForegroundColor Gray
    Write-Host "    - Central API: $($envVars['API_URL'])" -ForegroundColor Gray
    Write-Host ""

    if ($failCount -eq 0) {
        Write-Host "  ✅ 모든 서비스가 성공적으로 배포되었습니다!" -ForegroundColor Green
        Write-Host ""
        exit 0
    } else {
        Write-Host "  ⚠️  일부 서비스 배포에 실패했습니다." -ForegroundColor Yellow
        Write-Host "     실패한 서비스를 개별적으로 재배포해주세요." -ForegroundColor Yellow
        Write-Host ""
        exit 1
    }

} catch {
    Write-Host ""
    Write-Host "❌ 배포 프로세스 오류: $_" -ForegroundColor Red
    Write-Host ""
    Write-Host "스택 트레이스:" -ForegroundColor Yellow
    Write-Host $_.ScriptStackTrace -ForegroundColor Gray
    exit 1
}
