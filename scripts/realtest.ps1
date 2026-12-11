# 真实投递验证脚本（Windows PowerShell）
#
# 作用：用你自己的 SMTP 账户，把一封测试信真的发到你自己指定的邮箱，
#       全程走 Web 的正式链路（配置 → 邮局 → 模板 → 任务 → 投递 → 结果导出）。
#
# 用法（先启动 Web：scripts\start-web.bat）：
#   powershell -ExecutionPolicy Bypass -File scripts\realtest.ps1 `
#     -SmtpHost smtp.gmail.com -SmtpPort 587 -Encryption StartTLS `
#     -SmtpUser you@gmail.com -SmtpPass "应用专用密码" `
#     -To you@example.com
#
# 先只验连接、不发信（推荐首次）：
#   powershell -ExecutionPolicy Bypass -File scripts\realtest.ps1 `
#     -SmtpHost smtp.gmail.com -SmtpPort 587 -SmtpUser you@gmail.com -SmtpPass "..." -To you@example.com -DryRun
#
# 说明：
# - 密码只在本进程内存与本地数据库（AES-256-GCM 加密）中使用，不会打印。
# - 该脚本会新建一个收件人列表与任务，不改动你已有的列表内容。

[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$SmtpHost,
    [int]$SmtpPort = 587,
    [ValidateSet('StartTLS', 'SSL', '自动', '无')][string]$Encryption = 'StartTLS',
    [Parameter(Mandatory = $true)][string]$SmtpUser,
    # 密码可留空：留空时只验证连接与 TLS，跳过 AUTH（适合先确认端口/指纹是否可用）
    [string]$SmtpPass = '',
    [Parameter(Mandatory = $true)][string]$To,
    [string]$FromEmail = '',
    [string]$FromName  = '真实投递测试',
    [string]$BaseUrl   = 'http://127.0.0.1:18080',
    [string]$AdminEmail = 'admin@localhost',
    [string]$AdminPass  = $env:XJ_ADMIN_PASSWORD,
    [switch]$DryRun,
    [int]$WaitSeconds = 60
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

$api = "$BaseUrl/api"
$session = $null

function Send-Json {
    param([string]$Path, [string]$Method = 'POST', $Body)
    $bytes = [System.Text.Encoding]::UTF8.GetBytes(($Body | ConvertTo-Json -Depth 8))
    return Invoke-RestMethod "$api$Path" -Method $Method -Body $bytes `
        -ContentType 'application/json; charset=utf-8' -WebSession $script:session
}

function Step($n, $msg) { Write-Host "`n[$n] $msg" -ForegroundColor Cyan }
function Ok($msg)       { Write-Host "    OK   $msg" -ForegroundColor Green }
function Bad($msg)      { Write-Host "    FAIL $msg" -ForegroundColor Red }

if (-not $AdminPass) {
    throw '缺少管理员密码：用 -AdminPass 传入，或先设置环境变量 XJ_ADMIN_PASSWORD'
}
if (-not $FromEmail) { $FromEmail = $SmtpUser }

# 0) 登录
Step 0 '登录 Web'
try {
    $loginBody = @{ email = $AdminEmail; password = $AdminPass }
    Invoke-RestMethod "$api/login" -Method Post `
        -Body ([System.Text.Encoding]::UTF8.GetBytes(($loginBody | ConvertTo-Json))) `
        -ContentType 'application/json; charset=utf-8' -SessionVariable session | Out-Null
    Ok "已登录 $AdminEmail"
} catch {
    Bad "登录失败：$($_.Exception.Message)"
    throw
}

# 1) 保存设置：邮局模式、单线程、无间隔，方便看清单封过程
Step 1 '写入设置（邮局模式 / 并发 1 / 无间隔）'
$st = @{
    concurrency = 1; per_account_concurrency = 1; interval_ms = 0; retries = 0
    connect_timeout_s = 20; fail_threshold = 5
    sender_name = $FromName; sender_user = ($FromEmail -split '@')[0]
    sender_email_fixed = $true; sender_email = $FromEmail
    backtest_enabled = $false; backtest_every = 0; backtest_email = ''
    mode = '邮局'
    fast_proxy_enabled = $false; fast_proxy = ''; fast_rotate_every = 50; fast_dns = '8.8.8.8:53'
    fast_helo = $true; fast_helo_mode = '随机真域名'; fast_helo_value = ''; fast_helo_file = ''; fast_helo_suffix = ''
    fast_tls = '自动'; fast_dkim = $false; fast_dkim_wildcard = $false
    header_disable_mask = 0
    html_perturb = $true; utls_profile = 'Chrome'; cert_per_conn = $false
}
Send-Json '/settings' 'Put' $st | Out-Null
Ok '设置已保存'

# 2) 建邮局（同主机+用户名会去重；已存在则更新密码与启用状态）
Step 2 "配置邮局 $SmtpHost`:$SmtpPort / $Encryption"
$accBody = @{
    name = "$SmtpHost"; host = $SmtpHost; port = $SmtpPort; encryption = $Encryption
    username = $SmtpUser; password = $SmtpPass
    from_email = $FromEmail; from_name = $FromName; enabled = $true
}
$existing = (Invoke-RestMethod "$api/smtp-accounts" -WebSession $session).accounts |
    Where-Object { $_.host -eq $SmtpHost -and $_.username -eq $SmtpUser } |
    Select-Object -First 1
if ($existing) {
    $acc = Send-Json "/smtp-accounts/$($existing.id)" 'Put' $accBody
    Ok "复用已有邮局 id=$($existing.id)（已刷新密码与启用状态）"
} else {
    $acc = Send-Json '/smtp-accounts' 'Post' $accBody
    Ok "邮局 id=$($acc.id)"
}

# 3) 连接自检（不投递）
Step 3 '连接自检（TCP → EHLO → TLS → AUTH，不发信）'
$probe = Send-Json "/smtp-accounts/$($acc.id)/test" 'Post' @{}
foreach ($s in $probe.steps) {
    if ($s.ok) { Ok ("{0,-14} {1,5}ms  {2}" -f $s.name, $s.ms, $s.detail) }
    else       { Bad ("{0,-14} {1,5}ms  {2}" -f $s.name, $s.ms, $s.detail) }
}
if ($probe.tls_version) { Write-Host "    TLS=$($probe.tls_version)  JA3=$($probe.ja3)  档位=$($probe.profile)" }
if (-not $probe.ok) {
    throw "连接自检未通过：$($probe.error)"
}
Ok '连接自检通过'

if ($DryRun) {
    Write-Host "`nDryRun：已完成连接与认证验证，未创建任务、未投递。" -ForegroundColor Yellow
    return
}

# 4) 收件人列表
Step 4 "准备收件人 $To"
$listName = '真实测试-' + (Get-Date -Format 'MMdd-HHmmss')
$list = Send-Json '/lists' 'Post' @{ name = $listName }
$imp  = Send-Json "/lists/$($list.id)/recipients" 'Post' @{ text = "$To,真实测试" }
Ok $imp.message

# 5) 模板（含中文与变量，便于核对渲染）
Step 5 '创建模板'
$subject = '真实投递测试 {random_number}'
$body = @"
这是一封来自 Web 发件平台的真实测试邮件。

收件人：{to_email}
姓名变量：{to_name}
批次：{batch_id}  序号：{seq}
随机 ID：{random_id}
发件人：{sender_name} <{sender_email}>
时间：{datetime}
"@
$tpl = Send-Json '/templates' 'Post' @{
    name = '真实测试模板-' + (Get-Date -Format 'HHmmss')
    subject = $subject; text_body = $body
    html_body = '<html><body><h3>真实投递测试</h3><p>你好 {to_name}</p><p>批次 {batch_id}</p></body></html>'
    charset = 'UTF-8'; transfer_encoding = 'base64'; headers = @()
}
Ok "模板 id=$($tpl.id)"

# 6) 建任务并启动
Step 6 '创建任务并启动'
$task = Send-Json '/tasks' 'Post' @{ name = '真实测试-' + (Get-Date -Format 'HHmmss'); template_id = $tpl.id; list_id = $list.id }
$taskId = $task.task.id
Send-Json "/tasks/$taskId/start" 'Post' @{} | Out-Null
Ok "任务 #$taskId 已启动，共 $($task.task.total) 封"

# 7) 等待终态
Step 7 "等待投递完成（最多 $WaitSeconds 秒）"
$deadline = (Get-Date).AddSeconds($WaitSeconds)
do {
    Start-Sleep -Milliseconds 500
    $sum = Invoke-RestMethod "$api/tasks/$taskId" -WebSession $session
} while ($sum.task.state -eq '运行中' -and (Get-Date) -lt $deadline)

Write-Host "`n    终态=$($sum.task.state)  成功=$($sum.counters.ok) 失败=$($sum.counters.fail) 不存在=$($sum.counters.no_such) 待发=$($sum.counters.pending)"
foreach ($l in $sum.recent) {
    $line = "    {0,-28} code={1} stage={2} {3}ms {4}" -f $l.recipient, $l.code, $l.stage, $l.elapsed_ms, $l.error
    if ($l.ok) { Write-Host $line -ForegroundColor Green } else { Write-Host $line -ForegroundColor Red }
}

# 8) 落库明细与导出
Step 8 '投递明细'
$logs = Invoke-RestMethod "$api/tasks/$taskId/logs?limit=10" -WebSession $session
$logs.logs | Select-Object recipient, account, mx_host, helo, tls_profile, ja3, code, ok, elapsed_ms |
    Format-Table -AutoSize | Out-String -Width 200 | Write-Host

if ($sum.counters.ok -gt 0) {
    Write-Host "`n真实投递成功。请到收件箱确认（含垃圾箱），并检查主题/正文变量是否已渲染。" -ForegroundColor Green
    Write-Host "如需导出结果：打开 $BaseUrl/#tasks，在任务 #$taskId 行点「导出成功」。" -ForegroundColor Gray
} else {
    Write-Host "`n投递未成功，先看上面的 stage 与错误码：" -ForegroundColor Yellow
    Write-Host "  auth      → 用户名/密码/应用专用密码不正确，或该服务要求 OAuth" -ForegroundColor Gray
    Write-Host "  connect   → 端口不通或被墙；试 465(SSL) 或 587(StartTLS)" -ForegroundColor Gray
    Write-Host "  rcpt      → 收件地址被拒（550 表示不存在）" -ForegroundColor Gray
    Write-Host "  data      → 内容被反垃圾策略拒收（554/5.7.x）" -ForegroundColor Gray
}
