<#
.SYNOPSIS
    Trae IDE Hook Bridge - Forwards hook events to the DutyOn (开工啦) desktop application.
.DESCRIPTION
    This script is called by Trae/Qoder/Cursor's Hook system for each AI
    lifecycle event. It reads the hook event JSON from stdin, enriches it
    with project information, and sends it to the DutyOn app's local HTTP
    server (http://127.0.0.1:17521/hook). The script is designed to be fast
    and non-blocking - if the pet is not running, it exits silently without
    affecting the AI's workflow.

    Diagnostic log is written to ~/.dutyon/hooks/bridge.log so we can confirm
    whether the IDE is actually invoking the hook.

    The -Ide argument ("trae" / "qoder" / "cursor" / "codex" / "claude" / "antigravity") is passed by the
installed hook command so the pet can badge each session with its source
    IDE. Cursor's stdin payload carries no event name, so its installed
    commands also pass -HookEvent (normalized to the canonical
    hook_event_name). The parameter must NOT be named `$Event` — that name
    broke JSON parsing in field testing (every event degraded to a String).
#>

param([string]$Ide = '', [string]$HookEvent = '')

# Cursor requires a valid response from observer hooks even when DutyOn is
# unavailable. This hook adds no restriction; Cursor's own permissions apply.
if ($Ide -eq 'cursor') {
  if ($HookEvent -in @('preToolUse', 'subagentStart')) { [Console]::Out.WriteLine('{"permission":"allow"}') }
  elseif ($HookEvent -eq 'beforeSubmitPrompt') { [Console]::Out.WriteLine('{"continue":true}') }
}
# Antigravity hooks require a JSON response on stdout even when DutyOn is
# unavailable. PreToolUse "allow" delegates to the next hook or default policy
# (does NOT auto-approve); Stop "stop" (any non-"continue" value) allows stop.
if ($Ide -eq 'antigravity') {
  if ($HookEvent -eq 'PreToolUse') { [Console]::Out.WriteLine('{"decision":"allow"}') }
  elseif ($HookEvent -eq 'Stop') { [Console]::Out.WriteLine('{"decision":"stop"}') }
  else { [Console]::Out.WriteLine('{}') }
}

$ErrorActionPreference = 'SilentlyContinue'

# --- Diagnostic logging (never breaks the hook on failure) ---
function Write-BridgeLog($msg) {
  try {
    $logDir = Join-Path $env:USERPROFILE '.dutyon\hooks'
    $logPath = Join-Path $logDir 'bridge.log'
    if (-not (Test-Path $logDir)) { New-Item -ItemType Directory -Force -Path $logDir | Out-Null }
    # --- Log rotation: if the file exceeds ~500 lines, trim it down to the
    # last 250 lines so the diagnostic log can't grow unbounded across
    # many hook invocations. `@(...)` wraps so an empty file reports Count 0.
    if (Test-Path $logPath) {
      $lines = @(Get-Content -Path $logPath -ErrorAction SilentlyContinue)
      if ($lines.Count -gt 500) {
        $lines[-250..-1] | Set-Content -Path $logPath -Encoding UTF8 -ErrorAction SilentlyContinue
      }
    }
    $ts = (Get-Date).ToString('yyyy-MM-dd HH:mm:ss')
    Add-Content -Path $logPath -Value "[$ts] $msg" -Encoding UTF8
  } catch { }
}

Write-BridgeLog "INVOKED pid=$PID"

# Read JSON from stdin as raw bytes and decode as UTF-8. The IDEs emit UTF-8
# JSON, but [Console]::In.ReadToEnd() decodes with the console code page (GBK
# on zh-CN Windows), which mangles any non-ASCII content (Chinese user names,
# prompts, tool output) and makes ConvertFrom-Json fail on every such event.
$stdinText = ''
try {
  $stdIn = [Console]::OpenStandardInput()
  $ms = New-Object System.IO.MemoryStream
  # Bound stdin + HTTP time to fit Codex Interrupt/SessionEnd's 3s maximum.
  # Use async copy with a 500ms timeout — if the parent process (IDE hook
  # runner) doesn't close stdin (e.g. Trae IDE bug or orphaned process),
  # CopyTo would block forever, leaking a powershell process and locking
  # bridge.log. Drop incomplete input when this deadline expires.
  $copyTask = $stdIn.CopyToAsync($ms)
  if (-not $copyTask.Wait(500)) {
    Write-BridgeLog 'stdin read timeout; dropping incomplete event'
    try { $stdIn.Close() } catch { }
    exit 0
  }
  $stdinText = [System.Text.Encoding]::UTF8.GetString($ms.ToArray())
} catch {
  Write-BridgeLog 'stdin read failed'
  exit 0
}
# Cursor writes its JSON with a UTF-8 BOM, which ConvertFrom-Json rejects
# ("invalid JSON primitive"); strip it before parsing.
$stdinText = $stdinText.TrimStart([char]0xFEFF)

if ([string]::IsNullOrWhiteSpace($stdinText)) {
  Write-BridgeLog "empty stdin, exit"
  exit 0
}

try {
  $event = $stdinText | ConvertFrom-Json -ErrorAction Stop
  if ($null -eq $event -or $event -isnot [System.Management.Automation.PSCustomObject]) {
    exit 0
  }
} catch {
  Write-BridgeLog 'JSON parse failed'
  exit 0
}

Write-BridgeLog "event=$($event.hook_event_name) session=$($event.session_id)"

# Cursor's stdin payload carries its own hook_event_name, but in camelCase
# (postToolUse, stop, ...), which the state machine does not match. The
# installed hook command bakes the event in via -HookEvent; always override
# with the canonical PascalCase name.
if ($Ide -eq 'antigravity') {
  # Antigravity sends camelCase protojson fields (conversationId, hookEventName,
  # workspacePaths, toolCall.{id,name}, terminationReason, error).
  $agyEvent = if (-not [string]::IsNullOrWhiteSpace($HookEvent)) { $HookEvent } else { $event.hookEventName }
  $normalized = switch ($agyEvent) {
    'SessionStart'   { 'SessionStart' }
    'PreInvocation'  { 'PreModelRequest' }
    'PostInvocation' { 'PostModelRequest' }
    'PreToolUse'     { 'PreToolUse' }
    'PostToolUse'    {
      if (-not [string]::IsNullOrWhiteSpace($event.error)) { 'PostToolUseFailure' } else { 'PostToolUse' }
    }
    'Stop' {
      switch ($event.terminationReason) {
        'USER_CANCELED' { 'Interrupt' }
        { $_ -in @('ERROR', 'MAX_INVOCATIONS', 'MAX_FORCED_INVOCATIONS',
                   'MAX_TOKEN_BUDGET_EXCEEDED', 'TERMINAL_CUSTOM_HOOK') } { 'StopFailure' }
        default {
          # Antigravity emits Stop with fullyIdle=false whenever the agent yields
          # a turn to wait for background commands or subagents. Keep the session
          # active instead of triggering a false completion + restart cycle.
          if ($event.fullyIdle -is [bool] -and -not $event.fullyIdle) { 'PostModelRequest' }
          else { 'Stop' }
        }
      }
    }
    default { $agyEvent }
  }
  if (-not [string]::IsNullOrWhiteSpace($normalized)) {
    $event | Add-Member -NotePropertyName 'hook_event_name' -NotePropertyValue $normalized -Force
  }
  if (-not [string]::IsNullOrWhiteSpace($event.conversationId)) {
    $event | Add-Member -NotePropertyName 'session_id' -NotePropertyValue $event.conversationId -Force
  }
  if ($event.toolCall) {
    if (-not [string]::IsNullOrWhiteSpace($event.toolCall.name)) {
      $event | Add-Member -NotePropertyName 'tool_name' -NotePropertyValue $event.toolCall.name -Force
    }
    if (-not [string]::IsNullOrWhiteSpace($event.toolCall.id)) {
      $event | Add-Member -NotePropertyName 'tool_use_id' -NotePropertyValue $event.toolCall.id -Force
    }
  }
} elseif (-not [string]::IsNullOrWhiteSpace($HookEvent)) {
  $normalized = switch ($HookEvent) {
    'sessionStart'       { 'SessionStart' }
    'beforeSubmitPrompt' { 'UserPromptSubmit' }
    'preToolUse'         { 'PreToolUse' }
    'postToolUse'        { 'PostToolUse' }
    'postToolUseFailure' { 'PostToolUseFailure' }
    'sessionEnd'        { 'SessionEnd' }
    'subagentStart'     { 'SubagentStart' }
    'subagentStop'      { 'SubagentStop' }
    'preCompact'        { 'PreCompact' }
    'stop'               { 'Stop' }
    default              { $HookEvent }
  }
  $event | Add-Member -NotePropertyName 'hook_event_name' -NotePropertyValue $normalized -Force
}
# Cursor keys sessions by conversation_id; the state machine keys by
# session_id, so backfill to keep a session's events correlatable.
if ($Ide -eq 'cursor' -and -not [string]::IsNullOrWhiteSpace($event.conversation_id)) {
  $sid = $event.conversation_id
  $event | Add-Member -NotePropertyName 'session_id' -NotePropertyValue $sid -Force
}
if ($Ide -eq 'cursor') {
  foreach ($pair in @(@('generation_id', 'turn_id'), @('subagent_id', 'agent_id'),
                      @('parent_conversation_id', 'parent_session_id'))) {
    if (-not [string]::IsNullOrWhiteSpace($event.($pair[0]))) {
      $event | Add-Member -NotePropertyName $pair[1] -NotePropertyValue $event.($pair[0]) -Force
    }
  }
}
# Cursor tool payloads may nest the tool name (toolInfo.name / tool.name);
# the state machine reads tool_name for the AskUserQuestion alert signal, so
# normalize whatever shape arrives.
if ($Ide -eq 'cursor' -and [string]::IsNullOrWhiteSpace($event.tool_name)) {
  $tn = $event.toolInfo.name
  if ([string]::IsNullOrWhiteSpace($tn)) { $tn = $event.tool.name }
  if (-not [string]::IsNullOrWhiteSpace($tn)) {
    $event | Add-Member -NotePropertyName 'tool_name' -NotePropertyValue $tn -Force
  }
}

# Payload is authoritative. Other IDEs' inherited environment must not steal
# a Codex session's project. Only consult this IDE's environment as a fallback.
$projectDir = $event.project_path
# Antigravity mounts workspaces in workspacePaths (preferred over cwd so
# subdirectory commands stay under the owning workspace).
if ($Ide -eq 'antigravity' -and [string]::IsNullOrWhiteSpace($projectDir)) {
  $paths = $event.workspacePaths
  if ($paths -and @($paths).Count -gt 0) { $projectDir = @($paths)[0] }
}
# Claude Code's cwd follows the agent (cd, worktrees); CLAUDE_PROJECT_DIR is
# the project root its own hook runner exports and stays put for the session.
if ($Ide -eq 'claude' -and [string]::IsNullOrWhiteSpace($projectDir)) { $projectDir = $env:CLAUDE_PROJECT_DIR }
if ([string]::IsNullOrWhiteSpace($projectDir)) { $projectDir = $event.cwd }
if ([string]::IsNullOrEmpty($projectDir)) {
  # Cursor payloads may expose the workspace as workspace_roots instead of cwd.
  $roots = $event.workspace_roots
  if ($roots -and @($roots).Count -gt 0) { $projectDir = @($roots)[0] }
}
if ([string]::IsNullOrWhiteSpace($projectDir)) {
  $projectDir = switch ($Ide) {
    'antigravity' { '' }
    'codex' { $env:CODEX_PROJECT_DIR }
    'cursor' { $env:CURSOR_PROJECT_DIR }
    'qoder' { $env:QODER_PROJECT_DIR }
    default {
      if ($env:TRAE_PROJECT_DIR) { $env:TRAE_PROJECT_DIR }
      elseif ($env:CLAUDE_PROJECT_DIR) { $env:CLAUDE_PROJECT_DIR }
      elseif (-not $Ide) { $env:QODER_PROJECT_DIR }
    }
  }
}

# Claude Code worktree sessions and agents run in <project>/.claude/worktrees/<name>;
# report them under the project they belong to, not as a row of their own.
if ($Ide -eq 'claude' -and $projectDir -match '^(.+?)[\\/]\.claude[\\/]worktrees[\\/][^\\/]+[\\/]?$') {
  $projectDir = $Matches[1]
}

$projectName = ''
if (-not [string]::IsNullOrEmpty($projectDir)) {
  try {
    $directory = Get-Item -LiteralPath $projectDir -Force -ErrorAction Stop
    for ($linkDepth = 0; $directory.PSIsContainer -and $directory.Target -and $linkDepth -lt 8; $linkDepth++) {
      $target = @($directory.Target)[0]
      if (-not [IO.Path]::IsPathRooted($target)) { $target = Join-Path $directory.Parent.FullName $target }
      $directory = Get-Item -LiteralPath $target -Force -ErrorAction Stop
    }
    if ($directory.PSIsContainer) {
      if ($directory.Parent) {
        $actualDirectory = Get-ChildItem -LiteralPath $directory.Parent.FullName -Directory -Force -ErrorAction Stop |
          Where-Object { $_.Name -eq $directory.Name } | Select-Object -First 1
        if ($actualDirectory) { $directory = $actualDirectory }
      }
      $projectDir = $directory.FullName
    }
  } catch {}
  $projectName = ($projectDir.TrimEnd('\', '/') -split '[\\/]')[-1]
  try {
    $nameFile = Get-Item -LiteralPath (Join-Path $projectDir '.dutyon-project.json') -ErrorAction Stop
    if (-not $nameFile.PSIsContainer -and $nameFile.Length -le 4096) {
      $projectSettings = [IO.File]::ReadAllText($nameFile.FullName, [Text.Encoding]::UTF8) | ConvertFrom-Json -ErrorAction Stop
      if ($projectSettings.name -is [string] -and $projectSettings.name.Trim() -match '^[^\p{C}]{1,128}$') {
        $projectName = $projectSettings.name.Trim()
      }
    }
  } catch {}
}
if ($Ide -eq 'cursor' -or $Ide -eq 'antigravity') {
  $extra = if ($Ide -eq 'antigravity' -and $HookEvent -eq 'Stop') { " reason=$($event.terminationReason) idle=$($event.fullyIdle)" } else { '' }
  Write-BridgeLog "$Ide normalized event=$($event.hook_event_name) tool=$($event.tool_name) session=$($event.session_id) project=$projectName$extra"
}

# IDE kind: the explicit -Ide argument wins; fall back to the runner's env
# marker (covers legacy hook commands installed without the argument).
if ([string]::IsNullOrEmpty($Ide)) {
  if (-not [string]::IsNullOrEmpty($env:QODER_PROJECT_DIR)) {
    $Ide = 'qoder'
  } elseif (-not [string]::IsNullOrEmpty($env:TRAE_PROJECT_DIR) -or -not [string]::IsNullOrEmpty($env:CLAUDE_PROJECT_DIR)) {
    $Ide = 'trae'
  }
}

# Enrich the event with project info
$event | Add-Member -NotePropertyName "project_path" -NotePropertyValue $projectDir -Force
$event | Add-Member -NotePropertyName "project_name" -NotePropertyValue $projectName -Force
if (-not [string]::IsNullOrEmpty($Ide)) {
  $event | Add-Member -NotePropertyName "ide" -NotePropertyValue $Ide -Force
}

# Add timestamp
$event | Add-Member -NotePropertyName "timestamp" -NotePropertyValue ([DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()) -Force

# Reject uncorrelatable payloads rather than merging them into a fake session.
if ([string]::IsNullOrWhiteSpace($event.session_id) -or
    [string]::IsNullOrWhiteSpace($event.hook_event_name)) { exit 0 }

# Forward status metadata only. Prompts, tool inputs and tool output are not
# needed by the pet and must not end up in its diagnostic log.
$payload = @{}
foreach ($key in @('session_id', 'hook_event_name', 'project_path', 'project_name',
                  'cwd', 'ide', 'timestamp', 'tool_name', 'tool_use_id',
                  'notification_type', 'message', 'source', 'turn_id',
                  'agent_id', 'parent_session_id', 'request_id')) {
  if ($null -ne $event.$key) { $payload[$key] = $event.$key }
}
$bodyJson = $payload | ConvertTo-Json -Depth 4 -Compress
$bodyBytes = [System.Text.Encoding]::UTF8.GetBytes($bodyJson)

# Send to DutyOn's HTTP server (with short timeout to avoid blocking AI)
try {
  $response = Invoke-RestMethod -Uri 'http://127.0.0.1:17521/hook' `
    -Method Post `
    -Body $bodyBytes `
    -ContentType 'application/json; charset=utf-8' `
    -TimeoutSec 1 `
    -ErrorAction Stop
  Write-BridgeLog "POST ok"
} catch {
  Write-BridgeLog 'POST failed (pet unavailable or hook rejected)'
  # Pet not running or error - exit silently, don't affect AI workflow
  exit 0
}

# Exit successfully with no stdout output (to not interfere with AI)
exit 0
