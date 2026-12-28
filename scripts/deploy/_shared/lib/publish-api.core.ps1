# ============================================================
# Authway Central API 배포 코어 로직 (타겟 무관)
# ============================================================
# 호출: prod/publish-api.ps1, staging/publish-api.ps1 에서 -Target 고정 후 invoke.
# 직접 호출도 가능하지만 권장하지 않음 (대상별 wrapper 사용).
# ============================================================

param(
    [Parameter(Mandatory = $true)]
    [ValidateSet("prod", "staging")]
    [string]$Target,

    [string]$ImageTag = "",
    [switch]$SkipBuild
)

if (-not $ImageTag) {
    $ImageTag = "v" + (Get-Date -Format "yyyyMMddHHmmss")
}

Write-Host "🚀 Authway Central API 배포 시작... (target=$Target)" -ForegroundColor Cyan
Write-Host ""

$LibDir = $PSScriptRoot
$SharedDir = Split-Path -Parent $LibDir
$DeployDir = Split-Path -Parent $SharedDir
$ScriptsDir = Split-Path -Parent $DeployDir
$ProjectRoot = Split-Path -Parent $ScriptsDir

. (Join-Path $SharedDir "load-env.ps1")
. (Join-Path $SharedDir "ci-gate.ps1")
. (Join-Path $SharedDir "az-retry.ps1")
. (Join-Path $SharedDir "app-secrets.ps1")

try {
    $envVars = Get-DeployEnv -Target $Target
    # 빨간 CI 위에서는 배포하지 않는다(끄기: AUTHWAY_SKIP_CI_CHECK=1).
    Assert-CiNotRed -ProjectRoot (Resolve-Path (Join-Path $PSScriptRoot "..\..\..\..")).Path

    # 중앙 API는 ADMIN_API_KEY / TOTP 암호화 키가 비어 있으면 기동 시점에
    # fail-closed로 거부한다. 2026-04 prod 사고 재발 방지 게이트.
    # (AUTHWAY_TOTP_ENCRYPTION_KEY 는 TOTP secret at-rest 암호화용 — 필수)
    # Google 자격증명은 기동을 막지 않지만, 비어 있으면 Google 로그인만 조용히
    # 실패하므로 여기서 함께 막는다.
    # 아래 비밀로 넣는 값(데이터베이스·Redis 비밀번호)도 비어 있으면
    # 비밀을 쓸 수 없으므로 함께 막는다.
    Test-DeploySecrets -EnvVars $envVars -RequiredKeys @('ADMIN_API_KEY', 'AUTHWAY_TOTP_ENCRYPTION_KEY', 'GOOGLE_CLIENT_ID', 'GOOGLE_CLIENT_SECRET', 'AUTHWAY_DATABASE_PASSWORD', 'AUTHWAY_REDIS_PASSWORD', 'AUTHWAY_HYDRA_TOKEN_HOOK_KEY', 'HYDRA_PUBLIC_INTERNAL_URL')

    Set-AzureSubscription -EnvVars $envVars
    $ReplicaArgs = @(Get-ReplicaCeilingArgs -EnvVars $envVars)
} catch {
    Write-Host "❌ preflight 실패: $_" -ForegroundColor Red
    exit 1
}

$RESOURCE_GROUP = $envVars['RESOURCE_GROUP']
$CONTAINER_APP_API = $envVars['CONTAINER_APP_API']
$GITHUB_USER = $envVars['GITHUB_USER']
$ImageName = "ghcr.io/$GITHUB_USER/authway-api:$ImageTag"

Write-Host "✓ 환경 변수 로드 완료 (target=$Target)" -ForegroundColor Green
Write-Host ""

if ($envVars['GITHUB_TOKEN']) {
    Write-Host "🔑 GitHub Container Registry 인증 중..." -ForegroundColor Yellow
    $envVars['GITHUB_TOKEN'] | docker login ghcr.io -u $GITHUB_USER --password-stdin 2>&1 | Out-Null
    if ($LASTEXITCODE -eq 0) {
        Write-Host "✓ GHCR 로그인 성공" -ForegroundColor Green
        Write-Host ""
    }
}

try {
    Write-Host "═══════════════════════════════════════════" -ForegroundColor Cyan
    Write-Host "  📦 Central API Container App 배포" -ForegroundColor Cyan
    Write-Host "═══════════════════════════════════════════" -ForegroundColor Cyan
    Write-Host ""

    if (-not $SkipBuild) {
        Write-Host "🔨 Docker 이미지 빌드 중..." -ForegroundColor Yellow
        Write-Host "   이미지: $ImageName" -ForegroundColor Gray
        Write-Host ""

        Push-Location $ProjectRoot
        # APP_VERSION build-arg stamps ImageTag into main.version (ldflag) →
        # cfg.App.Version → /health. 이 신호로 "새 이미지 배포됨" vs "이전 revision 서빙 중" 구분.
        docker build --no-cache `
            --build-arg APP_VERSION=$ImageTag `
            -t $ImageName -f Dockerfile .
        Pop-Location

        if ($LASTEXITCODE -ne 0) {
            throw "Docker 빌드 실패"
        }

        Write-Host ""
        Write-Host "☁️  GHCR에 푸시 중..." -ForegroundColor Yellow
        docker push $ImageName
        if ($LASTEXITCODE -ne 0) {
            throw "GHCR 푸시 실패"
        }

        Write-Host "✓ 이미지 빌드 및 푸시 완료" -ForegroundColor Green
        Write-Host ""
    }

    Write-Host "📦 Container App 업데이트 중..." -ForegroundColor Yellow
    Write-Host "   Resource Group: $RESOURCE_GROUP" -ForegroundColor Gray
    Write-Host "   Container App: $CONTAINER_APP_API" -ForegroundColor Gray
    Write-Host ""

    Write-Host "🔐 레지스트리 인증 구성 중..." -ForegroundColor Yellow
    Invoke-AzRetry -What "레지스트리 인증 설정" -Command {
        az containerapp registry set `
            --name $CONTAINER_APP_API `
            --resource-group $RESOURCE_GROUP `
            --server ghcr.io `
            --username $GITHUB_USER `
            --password $envVars['GITHUB_TOKEN'] | Out-Null
    }
    Write-Host "✓ 레지스트리 인증 설정 완료" -ForegroundColor Green
    Write-Host ""

    # Passwords and keys go in as Container App secrets, never as plain
    # environment values (app-secrets.ps1 says why). The update below refers to
    # them by name, so they are written first. sendway-api-key is the one
    # secret this script does not write: it is set on the app directly and
    # only referenced here.
    $appSecrets = [ordered]@{
        'admin-api-key'         = $envVars['ADMIN_API_KEY']
        'totp-encryption-key'   = $envVars['AUTHWAY_TOTP_ENCRYPTION_KEY']
        'database-password'     = $envVars['AUTHWAY_DATABASE_PASSWORD']
        'redis-password'        = $envVars['AUTHWAY_REDIS_PASSWORD']
        'google-client-secret'  = $envVars['GOOGLE_CLIENT_SECRET']
        'token-hook-key'        = $envVars['AUTHWAY_HYDRA_TOKEN_HOOK_KEY']
    }
    # While the at-rest key is being changed, the keys it replaced
    # (comma-separated). The API reseals what they sealed at startup; once its
    # log reports nothing unreadable they are removed from the .env, and the
    # next deploy removes them from the app.
    $optionalSecretEnv = @()
    if ($envVars['AUTHWAY_TOTP_ENCRYPTION_PREVIOUS_KEYS']) {
        $appSecrets['totp-encryption-previous-keys'] = $envVars['AUTHWAY_TOTP_ENCRYPTION_PREVIOUS_KEYS']
        $optionalSecretEnv += 'AUTHWAY_TOTP_ENCRYPTION_PREVIOUS_KEYS=secretref:totp-encryption-previous-keys'
        Write-Host "🔑 이전 at-rest 키 포함 — 기동 시 재봉인" -ForegroundColor Gray
    }
    # Optional: the login screen's Pages project, for the API to serve the
    # tenants' proved login domains at. The token is one that may edit Pages.
    $loginHosting = [bool]$envVars['AUTHWAY_LOGIN_HOSTING_API_TOKEN']
    if ($loginHosting) {
        $appSecrets['login-hosting-api-token'] = $envVars['AUTHWAY_LOGIN_HOSTING_API_TOKEN']
        $optionalSecretEnv += 'AUTHWAY_LOGIN_HOSTING_API_TOKEN=secretref:login-hosting-api-token'
    }
    Write-Host "🔐 Container App 비밀 반영 중: $($appSecrets.Keys -join ', ')" -ForegroundColor Yellow
    $revisionBefore = Get-LatestRevisionName -App $CONTAINER_APP_API -ResourceGroup $RESOURCE_GROUP
    Set-ContainerAppSecrets -App $CONTAINER_APP_API -ResourceGroup $RESOURCE_GROUP -Secrets $appSecrets
    Write-Host "✓ 비밀 반영 완료" -ForegroundColor Green
    Write-Host ""

    # Optional settings the target chooses; each is added only when its .env says
    # so. An empty array adds no argument.
    # A deployment that shares its Redis names its share.
    $optionalTargetEnv = @()
    if ($envVars['AUTHWAY_REDIS_KEY_PREFIX']) {
        $optionalTargetEnv = @("AUTHWAY_REDIS_KEY_PREFIX=$($envVars['AUTHWAY_REDIS_KEY_PREFIX'])")
        Write-Host "🔑 Redis key prefix: $($envVars['AUTHWAY_REDIS_KEY_PREFIX'])" -ForegroundColor Gray
    }
    # Optional: the most connections the app may hold open on a database server
    # it shares (the default, 100, is for a server of its own).
    if ($envVars['AUTHWAY_DATABASE_MAX_OPEN_CONNS']) {
        $optionalTargetEnv += "AUTHWAY_DATABASE_MAX_OPEN_CONNS=$($envVars['AUTHWAY_DATABASE_MAX_OPEN_CONNS'])"
        Write-Host "🔑 Database connection ceiling: $($envVars['AUTHWAY_DATABASE_MAX_OPEN_CONNS'])" -ForegroundColor Gray
    }
    if ($loginHosting) {
        $optionalTargetEnv += "AUTHWAY_LOGIN_HOSTING_ACCOUNT_ID=$($envVars['CLOUDFLARE_ACCOUNT_ID'])"
        $optionalTargetEnv += "AUTHWAY_LOGIN_HOSTING_PROJECT=$($envVars['CLOUDFLARE_PAGES_PROJECT_AUTH_UI'])"
        Write-Host "🔑 Login domains are served by $($envVars['CLOUDFLARE_PAGES_PROJECT_AUTH_UI'])" -ForegroundColor Gray
    }
    # Optional: a Redis that shards keys over nodes needs the cluster client.
    if ($envVars['AUTHWAY_REDIS_CLUSTER'] -eq 'true') {
        $optionalTargetEnv += 'AUTHWAY_REDIS_CLUSTER=true'
        Write-Host "🔑 Redis cluster client" -ForegroundColor Gray
    }
    # Optional: refuse a password that is being chosen when it is in a known data
    # breach (asks the public range service the first five characters of its
    # hash; off unless the target says so).
    if ($envVars['AUTHWAY_BREACHED_PASSWORD_CHECK'] -eq 'true') {
        $optionalTargetEnv += 'AUTHWAY_BREACHED_PASSWORD_CHECK=true'
        Write-Host "🔑 Breached password check on" -ForegroundColor Gray
    }

    # Accounts anyone who reaches the login screen can sign in as. The server
    # does not start with this in any environment but development and staging,
    # so a target of another kind is refused before the app is updated.
    if ($envVars['AUTHWAY_TEST_ACCOUNTS_ENABLED'] -eq 'true') {
        if ($envVars['APP_ENVIRONMENT'] -notin @('development', 'staging')) {
            throw "AUTHWAY_TEST_ACCOUNTS_ENABLED=true is only for development and staging (APP_ENVIRONMENT=$($envVars['APP_ENVIRONMENT']))"
        }
        $optionalTargetEnv += 'AUTHWAY_TEST_ACCOUNTS_ENABLED=true'
        Write-Host "🔑 Test accounts on: anyone who reaches the login screen can choose one" -ForegroundColor Yellow
    }

    Write-Host "🔄 이미지 및 환경 변수 업데이트 중..." -ForegroundColor Yellow

    # 콘솔의 주소들 — 첫째가 기본, 나머지는 CONSOLE_EXTRA_URLS(쉼표로 구분).
    $ConsoleUrls = (@($envVars['ADMIN_URL'], $envVars['CONSOLE_EXTRA_URLS']) | Where-Object { -not [string]::IsNullOrWhiteSpace($_) }) -join ','

    az containerapp update `
        --name $CONTAINER_APP_API `
        --resource-group $RESOURCE_GROUP `
        --image $ImageName `
        @ReplicaArgs `
        --set-env-vars `
            "AUTHWAY_APP_ENVIRONMENT=$($envVars['APP_ENVIRONMENT'])" `
            "PORT=8080" `
            "AUTHWAY_APP_PORT=8080" `
            "AUTHWAY_APP_BASE_URL=$($envVars['API_URL'])" `
            "AUTHWAY_APP_FRONTEND_URL=$($envVars['AUTH_UI_URL'])" `
            "AUTHWAY_APP_CONSOLE_URL=$ConsoleUrls" `
            "AUTHWAY_DATABASE_HOST=$($envVars['AUTHWAY_DATABASE_HOST'])" `
            "AUTHWAY_DATABASE_PORT=$($envVars['AUTHWAY_DATABASE_PORT'])" `
            "AUTHWAY_DATABASE_NAME=$($envVars['AUTHWAY_DATABASE_NAME'])" `
            "AUTHWAY_DATABASE_USER=$($envVars['AUTHWAY_DATABASE_USER'])" `
            "AUTHWAY_DATABASE_PASSWORD=secretref:database-password" `
            "AUTHWAY_DATABASE_SSL_MODE=require" `
            "AUTHWAY_REDIS_HOST=$($envVars['AUTHWAY_REDIS_HOST'])" `
            "AUTHWAY_REDIS_PORT=$($envVars['AUTHWAY_REDIS_PORT'])" `
            "AUTHWAY_REDIS_PASSWORD=secretref:redis-password" `
            "AUTHWAY_REDIS_DB=$($envVars['AUTHWAY_REDIS_DB'])" `
            $optionalTargetEnv `
            "AUTHWAY_REDIS_TLS_ENABLED=$($envVars['AUTHWAY_REDIS_TLS_ENABLED'])" `
            "AUTHWAY_HYDRA_ADMIN_URL=$($envVars['HYDRA_ADMIN_INTERNAL_URL'])" `
            "AUTHWAY_HYDRA_PUBLIC_URL=$($envVars['HYDRA_ISSUER'])" `
            "AUTHWAY_HYDRA_PUBLIC_BACKEND_URL=$($envVars['HYDRA_PUBLIC_INTERNAL_URL'])" `
            "AUTHWAY_HYDRA_TOKEN_HOOK_KEY=secretref:token-hook-key" `
            "AUTHWAY_CORS_ALLOWED_ORIGINS=$($envVars['CORS_ALLOWED_ORIGINS'])" `
            "AUTHWAY_ADMIN_API_KEY=secretref:admin-api-key" `
            "AUTHWAY_TOTP_ENCRYPTION_KEY=secretref:totp-encryption-key" `
            $optionalSecretEnv `
            "AUTHWAY_GOOGLE_ENABLED=true" `
            "AUTHWAY_GOOGLE_CLIENT_ID=$($envVars['GOOGLE_CLIENT_ID'])" `
            "AUTHWAY_GOOGLE_CLIENT_SECRET=secretref:google-client-secret" `
            "AUTHWAY_GOOGLE_REDIRECT_URL=$($envVars['API_URL'])/auth/google/callback" `
            "AUTHWAY_EMAIL_USE_SENDWAY=$($envVars['EMAIL_USE_SENDWAY'])" `
            "AUTHWAY_EMAIL_SENDWAY_BASE_URL=$($envVars['EMAIL_SENDWAY_BASE_URL'])" `
            "AUTHWAY_EMAIL_SENDWAY_API_KEY=secretref:sendway-api-key" `
            "AUTHWAY_EMAIL_FROM_EMAIL=$($envVars['EMAIL_FROM_EMAIL'])" `
            "AUTHWAY_EMAIL_FROM_NAME=$($envVars['EMAIL_FROM_NAME'])" `
            "AUTHWAY_LOG_LEVEL=$($envVars['LOG_LEVEL'])"

    if ($LASTEXITCODE -ne 0) {
        throw "Container App 업데이트 실패"
    }

    # The login backend no longer accepts calls from a separate service, so the
    # shared key it used to check is obsolete. Removed only after the new image
    # is in place: older images refuse to start without it. The rest are
    # settings the API no longer reads at all: JWT secrets from before tokens
    # came from the authorization server, and the retired Azure mail path.
    #
    # TODO: with the migration that drops admin_sessions, add
    # AUTHWAY_ADMIN_PASSWORD here and admin-password to $staleSecrets. Until then
    # the previous image can be put back, and it does not start without them.
    $staleEnv = @(
        'AUTHWAY_ADMIN_INTERNAL_API_KEY',
        'AUTHWAY_JWT_ACCESS_TOKEN_SECRET',
        'AUTHWAY_JWT_REFRESH_TOKEN_SECRET',
        'AUTHWAY_EMAIL_USE_AZURE',
        'AUTHWAY_EMAIL_AZURE_BASE_URL',
        'AUTHWAY_EMAIL_AZURE_FUNCTION_KEY',
        'AUTHWAY_EMAIL_AZURE_PROFILE'
    )
    # A prefix the target no longer sets must not stay on the app: an update
    # only adds variables.
    if (-not $envVars['AUTHWAY_REDIS_KEY_PREFIX']) {
        $staleEnv += 'AUTHWAY_REDIS_KEY_PREFIX'
    }
    if ($envVars['AUTHWAY_BREACHED_PASSWORD_CHECK'] -ne 'true') {
        $staleEnv += 'AUTHWAY_BREACHED_PASSWORD_CHECK'
    }
    if ($envVars['AUTHWAY_TEST_ACCOUNTS_ENABLED'] -ne 'true') {
        $staleEnv += 'AUTHWAY_TEST_ACCOUNTS_ENABLED'
    }
    if ($envVars['AUTHWAY_REDIS_CLUSTER'] -ne 'true') {
        $staleEnv += 'AUTHWAY_REDIS_CLUSTER'
    }
    if (-not $envVars['AUTHWAY_DATABASE_MAX_OPEN_CONNS']) {
        $staleEnv += 'AUTHWAY_DATABASE_MAX_OPEN_CONNS'
    }
    $staleSecrets = @('authway-admin-api-key')
    if (-not $envVars['AUTHWAY_TOTP_ENCRYPTION_PREVIOUS_KEYS']) {
        $staleEnv += 'AUTHWAY_TOTP_ENCRYPTION_PREVIOUS_KEYS'
        $staleSecrets += 'totp-encryption-previous-keys'
    }
    if (-not $loginHosting) {
        $staleEnv += 'AUTHWAY_LOGIN_HOSTING_API_TOKEN', 'AUTHWAY_LOGIN_HOSTING_ACCOUNT_ID', 'AUTHWAY_LOGIN_HOSTING_PROJECT'
        $staleSecrets += 'login-hosting-api-token'
    }
    $presentEnv = az containerapp show `
        --name $CONTAINER_APP_API `
        --resource-group $RESOURCE_GROUP `
        --query "properties.template.containers[0].env[].name" -o tsv
    # @(...) keeps a single match an array; a bare string would be passed to az
    # one character at a time.
    $toRemove = @($staleEnv | Where-Object { $presentEnv -contains $_ })
    if ($toRemove.Count -gt 0) {
        Write-Host "🧹 더 이상 쓰지 않는 환경 변수 제거: $($toRemove -join ', ')" -ForegroundColor Yellow
        az containerapp update `
            --name $CONTAINER_APP_API `
            --resource-group $RESOURCE_GROUP `
            --remove-env-vars $toRemove | Out-Null
        if ($LASTEXITCODE -ne 0) {
            throw "환경 변수 제거 실패"
        }
    }

    # Secrets nothing refers to any more: one created by hand and never
    # referenced (the admin key lives in admin-api-key), and previous at-rest
    # keys once the .env no longer lists them.
    Remove-StaleContainerAppSecrets -App $CONTAINER_APP_API -ResourceGroup $RESOURCE_GROUP -Names $staleSecrets
    Restart-IfNoNewRevision -App $CONTAINER_APP_API -ResourceGroup $RESOURCE_GROUP -RevisionBefore $revisionBefore

    Write-Host "🔐 환경 변수에 평문 비밀이 없는지 확인..." -ForegroundColor Yellow
    Assert-NoPlaintextSecretEnv -App $CONTAINER_APP_API -ResourceGroup $RESOURCE_GROUP

    # ============================================================
    # Post-deploy verification (version parity + admin-auth smoke + mail links + migrations)
    # ============================================================
    # 관리 API 가 인증 없이 열린 채 배포되는 회귀를 막는 게이트.
    #   1. /health.version == ImageTag        → 실제 새 이미지가 서빙 중인가
    #   2. adminAuth 라우트 4종 == 401|503     → adminAuth 미들웨어가 걸려 있나

    $ApiUrl = $envVars['API_URL']
    Write-Host ""
    Write-Host "🩺 post-deploy 검증: Container App 기동 대기(최대 120초)..." -ForegroundColor Yellow

    $healthyVersion = $null
    for ($i = 1; $i -le 24; $i++) {
        Start-Sleep -Seconds 5
        try {
            $h = Invoke-RestMethod -Uri "$ApiUrl/health" -Method Get -TimeoutSec 10 -ErrorAction Stop
            if ($h.version -eq $ImageTag) {
                $healthyVersion = $h.version
                break
            }
        } catch {
            # 기동 중 — 계속 대기
        }
    }

    if (-not $healthyVersion) {
        Write-Host "❌ /health 응답이 새 이미지 버전($ImageTag)을 반환하지 않음" -ForegroundColor Red
        Write-Host "   이전 revision이 서빙 중이거나 새 revision이 기동 실패했을 가능성." -ForegroundColor Yellow
        Write-Host "   점검: az containerapp revision list -g $RESOURCE_GROUP -n $CONTAINER_APP_API" -ForegroundColor Yellow
        throw "version-parity 검증 실패"
    }
    Write-Host "✓ /health.version = $healthyVersion (일치)" -ForegroundColor Green

    Write-Host "🔒 adminAuth smoke test..." -ForegroundColor Yellow
    $endpoints = @(
        @{Method='GET';  Path='/api/v1/clients'},
        @{Method='GET';  Path='/api/v1/users'},
        @{Method='PUT';  Path='/api/v1/clients/00000000-0000-0000-0000-000000000000'; Body='{}'},
        @{Method='POST'; Path='/api/v1/clients/00000000-0000-0000-0000-000000000000/regenerate-secret'}
    )
    $smokeFailures = @()
    foreach ($ep in $endpoints) {
        # 응답 코드 0 = 응답을 받지 못함(타임아웃·연결 실패). 그건 adminAuth 가
        # 깨졌다는 증거가 아니므로 몇 번 다시 묻는다 — 한 번의 무응답으로 정상
        # 배포를 「실패 + 롤백 권고」 로 보고한 적이 있다(2026-10-10). 받은 응답이
        # 401/503 이 아니면 그 자리에서 실패다.
        $code = 0
        for ($try = 1; $try -le 3 -and $code -eq 0; $try++) {
            if ($try -gt 1) { Start-Sleep -Seconds 5 }
            try {
                $params = @{
                    Uri = "$ApiUrl$($ep.Path)"
                    Method = $ep.Method
                    TimeoutSec = 10
                    SkipHttpErrorCheck = $true
                    ErrorAction = 'Stop'
                }
                if ($ep.Body) {
                    $params.Body = $ep.Body
                    $params.ContentType = 'application/json'
                }
                $resp = Invoke-WebRequest @params
                $code = [int]$resp.StatusCode
            } catch {
                $code = 0
                if ($_.Exception.Response) { $code = [int]$_.Exception.Response.StatusCode }
            }
        }
        $label = "$($ep.Method.PadRight(4)) $($ep.Path)"
        if ($code -eq 401 -or $code -eq 503) {
            Write-Host "  ✓ $label → $code" -ForegroundColor Green
        } else {
            Write-Host "  ❌ $label → $code (401/503 기대)" -ForegroundColor Red
            $smokeFailures += "$label=$code"
        }
    }

    if ($smokeFailures.Count -gt 0) {
        Write-Host ""
        Write-Host "❌ adminAuth smoke 실패: $($smokeFailures -join ', ')" -ForegroundColor Red
        Write-Host "   배포된 빌드가 adminAuth를 적용하지 않거나 API key env-var가 주입되지 않았습니다." -ForegroundColor Yellow
        Write-Host "   즉시 롤백 권고: az containerapp revision set-mode --mode single" -ForegroundColor Yellow
        throw "adminAuth smoke 검증 실패"
    }

    # ------------------------------------------------------------
    # Admin-console preflight smoke: can the console's browser reach the API?
    # ------------------------------------------------------------
    # 위 검사는 전부 서버발 요청이라 CORS preflight 를 거치지 않는다. 콘솔은 다른 출처에서
    # Authorization·X-Tenant-ID 를 붙여 호출하므로, 그 헤더를 CORS 가 허용하지 않으면
    # 브라우저가 요청을 보내기 전에 막고 API 로그에는 아무것도 남지 않는다.
    $AdminOrigin = $envVars['ADMIN_URL']
    Write-Host "🌐 admin-console preflight smoke..." -ForegroundColor Yellow
    if (-not $AdminOrigin) {
        Write-Host "  ⚠️  ADMIN_URL 미설정 — preflight 검사 생략" -ForegroundColor Yellow
    } else {
        $AdminOrigin = $AdminOrigin.TrimEnd('/')
        # 콜드 스타트 직후의 첫 요청은 10 초 안에 못 끝날 수 있다(2026-11-03 prod 에서 한 번 —
        # 서비스는 정상이었고 재실행이 통과). 응답이 없었던 경우에만 한 번 더 — 응답이 왔는데
        # 허용이 아니면 아래가 그대로 실패한다(재시도로 가리지 않는다).
        $preflight = $null
        foreach ($attempt in 1..2) {
            try {
                $preflight = Invoke-WebRequest -Uri "$ApiUrl/api/v1/webhooks" -Method Options -TimeoutSec 10 -SkipHttpErrorCheck -Headers @{
                    Origin = $AdminOrigin
                    'Access-Control-Request-Method' = 'GET'
                    'Access-Control-Request-Headers' = 'authorization,x-tenant-id'
                }
                break
            } catch {
                if ($attempt -eq 2) { throw }
                Write-Host "  ⚠️  preflight 응답 없음($($_.Exception.Message)) — 5초 뒤 한 번 더(콜드 스타트 직후일 수 있음)" -ForegroundColor Yellow
                Start-Sleep -Seconds 5
            }
        }
        $allowOrigin = "$($preflight.Headers['Access-Control-Allow-Origin'])"
        $allowHeaders = "$($preflight.Headers['Access-Control-Allow-Headers'])".ToLower() -split '\s*,\s*'
        $missing = @('authorization', 'x-tenant-id') | Where-Object { $allowHeaders -notcontains $_ }
        if ($allowOrigin -ne $AdminOrigin -or $missing) {
            Write-Host "  ❌ preflight → $([int]$preflight.StatusCode), allow-origin='$allowOrigin', 허용 안 됨: $($missing -join ',')" -ForegroundColor Red
            Write-Host "   콘솔이 API 를 호출할 수 없습니다 — CORS_ALLOWED_ORIGINS 또는 API 의 허용 헤더를 확인." -ForegroundColor Yellow
            throw "admin-console preflight 검증 실패"
        }
        Write-Host "  ✓ OPTIONS /api/v1/webhooks from $AdminOrigin → authorization, x-tenant-id 허용" -ForegroundColor Green
    }

    # ------------------------------------------------------------
    # Mail-link smoke: can a human actually reach what we email them?
    # ------------------------------------------------------------
    # 메일 링크가 가리키는 auth UI 주소가 틀린 채 배포되는 회귀를 막는 게이트.
    # 초대·매직링크·인증·재설정 링크는 전부 auth UI 호스트로 만들어진다. 그 호스트가
    # 틀리거나(구성) 딥링크를 서빙하지 않으면(CDN SPA fallback) 발송은 성공하는데
    # 수신자만 404 를 본다 — 어떤 API 응답으로도 드러나지 않는 침묵형 고장이다.
    #   1. /.well-known/authway-config 의 auth_ui == AUTH_UI_URL  → 배포된 바이너리가 받은 값이 맞나
    #   2. 링크 4종 cold GET == 200               → 그 호스트가 딥링크를 서빙하나
    # 메일을 실제로 보내지 않으므로 테스트 계정·bounce 를 남기지 않는다.

    $AuthUiUrl = $envVars['AUTH_UI_URL']
    Write-Host "✉️  mail-link smoke test..." -ForegroundColor Yellow

    if (-not $AuthUiUrl) {
        Write-Host "  ❌ AUTH_UI_URL 이 .env 에 없음" -ForegroundColor Red
        throw "mail-link smoke 검증 실패: AUTH_UI_URL 미설정"
    }

    try {
        $discovery = Invoke-RestMethod -Uri "$ApiUrl/.well-known/authway-config" -Method Get -TimeoutSec 10 -ErrorAction Stop
    } catch {
        throw "mail-link smoke 검증 실패: /.well-known/authway-config 조회 불가 ($_)"
    }

    if ($discovery.auth_ui -ne $AuthUiUrl) {
        Write-Host "  ❌ 배포된 auth_ui = '$($discovery.auth_ui)' (기대 '$AuthUiUrl')" -ForegroundColor Red
        Write-Host "     AUTHWAY_APP_FRONTEND_URL 주입이 누락됐거나 빈 값입니다." -ForegroundColor Yellow
        Write-Host "     빈 값은 viper 가 무시하고 기본값(localhost)으로 되돌립니다." -ForegroundColor Yellow
        throw "mail-link smoke 검증 실패: auth_ui 불일치"
    }
    Write-Host "  ✓ auth_ui = $AuthUiUrl (일치)" -ForegroundColor Green

    # 메일 템플릿이 만드는 경로 전부. 하나라도 404 면 그 메일은 도착해도 무용지물이다.
    $linkPaths = @(
        '/invitation/accept?token=deploy-probe',
        '/magic-link?token=deploy-probe',
        '/verify-email?token=deploy-probe',
        '/reset-password?token=deploy-probe'
    )
    $linkFailures = @()
    foreach ($path in $linkPaths) {
        # 응답이 아예 없을 때(0)만 다시 시도한다 — 정적 호스팅의 첫 응답이 늦는 일이 있다.
        # 404 같은 실제 답은 한 번으로 판정한다.
        $code = 0
        foreach ($attempt in 1..3) {
            try {
                $resp = Invoke-WebRequest -Uri "$AuthUiUrl$path" -Method Get -TimeoutSec 15 `
                    -SkipHttpErrorCheck -ErrorAction Stop
                $code = [int]$resp.StatusCode
            } catch {
                $code = 0
                if ($_.Exception.Response) { $code = [int]$_.Exception.Response.StatusCode }
            }
            if ($code -ne 0) { break }
            Start-Sleep -Seconds 3
        }
        if ($code -eq 200) {
            Write-Host "  ✓ $path → 200" -ForegroundColor Green
        } else {
            Write-Host "  ❌ $path → $code (200 기대)" -ForegroundColor Red
            $linkFailures += "$path=$code"
        }
    }

    if ($linkFailures.Count -gt 0) {
        Write-Host ""
        Write-Host "❌ mail-link smoke 실패: $($linkFailures -join ', ')" -ForegroundColor Red
        Write-Host "   auth UI 가 배포되지 않았거나, SPA 딥링크 fallback(_redirects 200 rewrite)이" -ForegroundColor Yellow
        Write-Host "   설정되지 않았습니다. 이 상태로는 초대 메일을 받은 사용자가 전원 404 를 봅니다." -ForegroundColor Yellow
        throw "mail-link smoke 검증 실패"
    }

    # ------------------------------------------------------------
    # Migrations: did the new image apply everything it ships?
    # ------------------------------------------------------------
    # The API applies migrations at startup and exits on failure, so a healthy
    # new version already implies success — this makes it explicit. The image
    # says which migrations it ships (/health); the database is checked
    # against that, not against this working tree: with -ImageTag -SkipBuild
    # the tree is not what is being deployed, and a migration file only in
    # the tree is not this deployment's to apply. An image from before it
    # named its migrations is checked against the tree, as before. Runs in
    # its own process because the checker ends with exit.
    Write-Host "🗄  migration status..." -ForegroundColor Yellow
    $checker = Join-Path $LibDir "check-migration-status.core.ps1"
    $shipped = ""
    try {
        $health = Invoke-RestMethod -Uri "$ApiUrl/health" -TimeoutSec 20
        if ($health.migrations) { $shipped = (@($health.migrations) -join ',') }
    } catch {
        Write-Host "⚠️  /health 에서 이미지의 마이그레이션 목록을 읽지 못함: $_" -ForegroundColor Yellow
    }
    if ($shipped -eq "") {
        Write-Host "ℹ️  이미지가 마이그레이션 목록을 말하지 않음 — 작업 트리를 기준으로 확인" -ForegroundColor Gray
    }
    & (Get-Process -Id $PID).Path -NoProfile -File $checker -Target $Target -Shipped $shipped | Out-Host
    switch ($LASTEXITCODE) {
        0 { Write-Host "✓ 마이그레이션 보류·실패 없음" -ForegroundColor Green }
        2 { throw "마이그레이션 검증 실패: 새 이미지 기동 후에도 보류 또는 실패 기록이 있음" }
        default {
            Write-Host "⚠️  마이그레이션 상태를 확인하지 못함(exit $LASTEXITCODE) — psql·DB 접근을 확인하고" -ForegroundColor Yellow
            Write-Host "   <target>/check-migration-status.ps1 로 직접 확인할 것. 배포 자체는 통과 처리." -ForegroundColor Yellow
        }
    }

    Write-Host ""
    Write-Host "═══════════════════════════════════════════" -ForegroundColor Green
    Write-Host "  ✅ Central API 배포 완료 (검증 통과)" -ForegroundColor Green
    Write-Host "═══════════════════════════════════════════" -ForegroundColor Green
    Write-Host ""
    Write-Host "🌐 API URL: $ApiUrl" -ForegroundColor Cyan
    Write-Host "🏷  배포 버전: $ImageTag" -ForegroundColor Cyan
    Write-Host ""

} catch {
    Write-Host ""
    Write-Host "❌ 배포 실패: $_" -ForegroundColor Red
    Write-Host ""
    if ((Get-Location).Path -ne $LibDir) {
        Pop-Location -ErrorAction SilentlyContinue
    }
    exit 1
}
