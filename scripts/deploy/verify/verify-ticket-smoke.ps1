# ============================================================
# Post-deploy smoke: an account an administrator creates, signed in by ticket
# ============================================================
# The shape of a program that operates an account (docs/api/login-flows.md,
# "POST /api/v1/login-flows/{flow}/ticket"):
#   a temporary tenant that allows automation accounts, a public client of it,
#   an automation account created through the admin API (no mail, no database),
#   a ticket; a "browser" (cookie jar) starts an ordinary authorization request,
#   the "program" posts the ticket from outside it (no cookies), the browser
#   follows the answer to a code; the tokens say account_kind and amr; the
#   ticket is not taken twice; no session is left (prompt=none → login_required).
# Everything it makes is removed at the end. It needs no database access.
#
#   verify/verify-ticket-smoke.ps1 -Target staging|prod
# ============================================================

param(
    [Parameter(Mandatory = $true)]
    [ValidateSet("prod", "staging")]
    [string]$Target
)

$ErrorActionPreference = "Stop"

$VerifyDir = $PSScriptRoot
if (-not $VerifyDir) { $VerifyDir = Split-Path -Parent $MyInvocation.MyCommand.Path }
$SharedDir = Join-Path (Split-Path -Parent $VerifyDir) "_shared"
. (Join-Path $SharedDir "load-env.ps1")

$envVars = Get-DeployEnv -Target $Target
$apiUrl = $envVars['API_URL']
$adminKey = $envVars['ADMIN_API_KEY']
if (-not $apiUrl -or -not $adminKey) {
    Write-Host "❌ API_URL · ADMIN_API_KEY 가 $Target 설정에 없다" -ForegroundColor Red
    exit 1
}
$apiUrl = $apiUrl.TrimEnd('/')

function Invoke-Admin {
    param([string]$Method, [string]$Path, $Body, [string]$TenantId)
    $curlArgs = @('-s', '-w', "`n%{http_code}", '-X', $Method, "$apiUrl$Path", '-H', "Authorization: Bearer $adminKey")
    if ($TenantId) { $curlArgs += @('-H', "X-Tenant-ID: $TenantId") }
    $tmp = $null
    if ($null -ne $Body) {
        $tmp = [System.IO.Path]::GetTempFileName()
        Set-Content -Path $tmp -Value ($Body | ConvertTo-Json -Compress -Depth 5) -NoNewline -Encoding UTF8
        $curlArgs += @('-H', 'Content-Type: application/json', '--data', "@$tmp")
    }
    $out = & curl.exe @curlArgs
    if ($tmp) { Remove-Item $tmp -ErrorAction SilentlyContinue }
    $lines = ($out -join "`n") -split "`n"
    $json = $null
    $text = ($lines[0..([Math]::Max(0, $lines.Count - 2))] -join "`n")
    if ($lines.Count -gt 1 -and $text) { try { $json = $text | ConvertFrom-Json } catch { } }
    return @{ Status = $lines[-1]; Text = $text; Json = $json }
}

# Follows redirects in the browser's cookie jar until the address carries a
# flow (a screen of the login UI), a code or an error.
function Invoke-Follow {
    param([string]$Url, [string]$Jar)
    for ($i = 0; $i -lt 15; $i++) {
        $headers = & curl.exe -s -o NUL -D - -c $Jar -b $Jar $Url
        $loc = $null
        foreach ($line in ($headers -split "`r?`n")) { if ($line -match '^[Ll]ocation:\s*(.+)$') { $loc = $matches[1].Trim() } }
        if (-not $loc) { return $Url }
        if ($loc.StartsWith('/')) { $u = [uri]$Url; $loc = "$($u.Scheme)://$($u.Authority)$loc" }
        $Url = $loc
        if ($Url -match '[?&](flow|code|error)=') { return $Url }
    }
    return $Url
}

function Get-Query([string]$Url, [string]$Name) {
    $q = ([uri]$Url).Query.TrimStart('?')
    foreach ($pair in $q -split '&') {
        $kv = $pair -split '=', 2
        if ($kv[0] -eq $Name) { return [uri]::UnescapeDataString($kv[1]) }
    }
    return $null
}

function Get-JwtPayload([string]$Jwt) {
    $p = $Jwt.Split('.')[1].Replace('-', '+').Replace('_', '/')
    switch ($p.Length % 4) { 2 { $p += '==' } 3 { $p += '=' } }
    return [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($p)) | ConvertFrom-Json
}

$suffix = -join ((48..57) + (97..122) | Get-Random -Count 8 | ForEach-Object { [char]$_ })
$redirectUri = "http://localhost:9999/verify-callback"
$tenantId = $null; $clientDbId = $null; $userId = $null
$jar = [System.IO.Path]::GetTempFileName()
$failed = $false

Write-Host ""
Write-Host "  🎫 로그인 티켓 스모크 (target=$Target)" -ForegroundColor Cyan
try {
    # The endpoints clients find: the issuer's discovery.
    $d = (& curl.exe -s "$($envVars['HYDRA_ISSUER'].TrimEnd('/'))/.well-known/openid-configuration") | ConvertFrom-Json
    if (-not $d.authorization_endpoint) { throw "발견 문서를 읽지 못함" }
    $caps = (& curl.exe -s "$apiUrl/api/v1/capabilities") | ConvertFrom-Json
    if (-not $caps.administrator_created_accounts) { throw "capabilities.administrator_created_accounts 가 true 가 아니다 — 새 판이 떠 있지 않다" }

    $t = Invoke-Admin -Method POST -Path "/api/v1/tenants" -Body @{ name = "verify-ticket-$suffix"; slug = "verify-ticket-$suffix"; settings = @{ automation_accounts = $true } }
    if ($t.Status -ne '201') { throw "임시 테넌트 생성 실패(HTTP $($t.Status)): $($t.Text)" }
    $tenantId = $t.Json.id
    Write-Host "   ✅ tenant=$tenantId (automation_accounts)" -ForegroundColor Green

    # The first call after idle can reach an authorization server that scaled to
    # zero (staging) and answers 500 once; one retry, said out loud.
    foreach ($attempt in 1..2) {
        $c = Invoke-Admin -Method POST -Path "/api/v1/clients" -Body @{
            tenant_id = $tenantId; name = "verify-ticket-$suffix"; public = $true; skip_consent = $true
            redirect_uris = @($redirectUri); allowed_origins = @("http://localhost:9999"); grant_types = @("authorization_code"); scopes = @("openid"); access_token_strategy = "jwt"
        }
        if ($c.Status -eq '201' -or $attempt -eq 2) { break }
        Write-Host "   ⚠️ client 생성 HTTP $($c.Status) — 15 초 뒤 한 번 더(스케일 0 에서 깨어나는 중일 수 있음)" -ForegroundColor Yellow
        Start-Sleep -Seconds 15
    }
    if ($c.Status -ne '201') { throw "client 생성 실패(HTTP $($c.Status)): $($c.Text)" }
    $clientDbId = $c.Json.client.id
    $clientId = $c.Json.client.client_id

    $u = Invoke-Admin -Method POST -Path "/api/v1/users" -TenantId $tenantId -Body @{ email = "verify-ticket-$suffix@authway.invalid"; name = "verify-ticket"; account_kind = "automation" }
    if ($u.Status -ne '201' -or $u.Json.user.account_kind -ne 'automation') { throw "automation 계정 생성 실패(HTTP $($u.Status)): $($u.Text)" }
    $userId = $u.Json.user.id
    Write-Host "   ✅ automation 계정 $userId" -ForegroundColor Green

    $k = Invoke-Admin -Method POST -Path "/api/v1/users/$userId/sign-in-tickets" -Body @{ client_id = $clientId }
    if ($k.Status -ne '201' -or -not $k.Json.ticket) { throw "티켓 발급 실패(HTTP $($k.Status))" }
    $ticket = $k.Json.ticket

    # The browser starts an ordinary request.
    $verifier = [guid]::NewGuid().ToString('N') + [guid]::NewGuid().ToString('N')
    $challenge = [Convert]::ToBase64String([Security.Cryptography.SHA256]::Create().ComputeHash([Text.Encoding]::ASCII.GetBytes($verifier))).TrimEnd('=').Replace('+', '-').Replace('/', '_')
    $authorize = "$($d.authorization_endpoint)?response_type=code&client_id=$([uri]::EscapeDataString($clientId))&redirect_uri=$([uri]::EscapeDataString($redirectUri))&scope=openid&state=s$suffix&nonce=n$suffix&code_challenge=$challenge&code_challenge_method=S256"
    $screen = Invoke-Follow -Url $authorize -Jar $jar
    $flow = Get-Query $screen 'flow'
    if (-not $flow) { throw "로그인 화면에 닿지 못함: $screen" }

    # The program posts the ticket from outside the browser: no cookies.
    $post = { param($f, $tk)
        $body = [System.IO.Path]::GetTempFileName()
        Set-Content -Path $body -Value (@{ ticket = $tk } | ConvertTo-Json -Compress) -NoNewline -Encoding UTF8
        $r = & curl.exe -s -w "`n%{http_code}" -X POST "$apiUrl/api/v1/login-flows/$([uri]::EscapeDataString($f))/ticket" -H 'Content-Type: application/json' --data "@$body"
        Remove-Item $body -ErrorAction SilentlyContinue
        $lines = ($r -join "`n") -split "`n"
        @{ Status = $lines[-1]; Json = (($lines[0..($lines.Count - 2)] -join "`n") | ConvertFrom-Json -ErrorAction SilentlyContinue) }
    }
    $answer = & $post $flow $ticket
    if ($answer.Status -ne '200' -or $answer.Json.next -ne 'redirect') { throw "티켓 로그인 실패(HTTP $($answer.Status))" }
    $back = Invoke-Follow -Url $answer.Json.redirect_to -Jar $jar
    $code = Get-Query $back 'code'
    if (-not $code) { throw "앱으로 code 가 오지 않음: $back" }
    $tok = (& curl.exe -s -X POST $d.token_endpoint -H 'Content-Type: application/x-www-form-urlencoded' `
        --data-urlencode "grant_type=authorization_code" --data-urlencode "code=$code" --data-urlencode "redirect_uri=$redirectUri" `
        --data-urlencode "client_id=$clientId" --data-urlencode "code_verifier=$verifier") | ConvertFrom-Json
    if (-not $tok.access_token -or -not $tok.id_token) { throw "토큰 교환 실패" }
    $at = Get-JwtPayload $tok.access_token
    $it = Get-JwtPayload $tok.id_token
    if ($at.sub -ne $userId -or $at.account_kind -ne 'automation' -or $it.account_kind -ne 'automation' -or (@($it.amr) -join ',') -ne 'ticket') {
        throw "토큰 클레임이 다르다: sub=$($at.sub) account_kind=$($at.account_kind)/$($it.account_kind) amr=$(@($it.amr) -join ',')"
    }
    Write-Host "   ✅ 티켓 → code → 토큰(account_kind=automation, amr=ticket)" -ForegroundColor Green

    # Not taken twice.
    $screen2 = Invoke-Follow -Url $authorize -Jar $jar
    $flow2 = Get-Query $screen2 'flow'
    if (-not $flow2) { throw "두 번째 요청이 로그인 화면에 닿지 않음 — 세션이 남았다: $screen2" }
    $again = & $post $flow2 $ticket
    if ($again.Status -ne '401') { throw "쓴 티켓이 다시 받아짐(HTTP $($again.Status))" }
    Write-Host "   ✅ 같은 티켓 두 번째 401 · 세션 없음(다음 요청은 로그인 화면)" -ForegroundColor Green

    $silent = Invoke-Follow -Url "$authorize&prompt=none" -Jar $jar
    if ((Get-Query $silent 'error') -ne 'login_required') {
        # The login screen may be opened first; it is told to go on without a form.
        $f = Get-Query $silent 'flow'
        if ($f) {
            $step = (& curl.exe -s -b $jar -c $jar "$apiUrl/api/v1/login-flows/$([uri]::EscapeDataString($f))") | ConvertFrom-Json
            if ($step.redirect_to) { $silent = Invoke-Follow -Url $step.redirect_to -Jar $jar }
        }
    }
    if ((Get-Query $silent 'error') -ne 'login_required') { throw "prompt=none 이 login_required 가 아니다: $silent" }
    Write-Host "   ✅ prompt=none → login_required" -ForegroundColor Green
} catch {
    $failed = $true
    Write-Host "❌ $($_.Exception.Message)" -ForegroundColor Red
} finally {
    if ($userId) { $r = Invoke-Admin -Method DELETE -Path "/api/v1/users/$userId"; if ($r.Status -notmatch '^20') { $failed = $true; Write-Host "❌ 계정 삭제 실패(HTTP $($r.Status))" -ForegroundColor Red } }
    if ($clientDbId) { $r = Invoke-Admin -Method DELETE -Path "/api/v1/clients/$($clientDbId)?strict_sync=true"; if ($r.Status -notmatch '^20') { $failed = $true; Write-Host "❌ client 삭제 실패(HTTP $($r.Status))" -ForegroundColor Red } }
    if ($tenantId) { $r = Invoke-Admin -Method DELETE -Path "/api/v1/tenants/$tenantId"; if ($r.Status -notmatch '^20') { $failed = $true; Write-Host "❌ 테넌트 삭제 실패(HTTP $($r.Status))" -ForegroundColor Red } }
    Remove-Item $jar -ErrorAction SilentlyContinue
}
if ($failed) { exit 1 }
Write-Host "✅ 로그인 티켓 스모크 통과" -ForegroundColor Green
