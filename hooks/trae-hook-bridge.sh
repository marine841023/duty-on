#!/usr/bin/env bash
# Trae IDE Hook Bridge (macOS / Linux) — mirrors trae-hook-bridge.ps1.
#
# Called by Trae IDE's Hook system for each AI lifecycle event. Reads the hook
# event JSON from stdin, enriches it with project information, and POSTs it to
# the DutyOn (开工啦) local HTTP server (http://127.0.0.1:17521/hook).
#
# Non-blocking by design: if the pet is not running or any step fails, exit 0
# silently so the AI's workflow is never affected.
#
# Diagnostic log: ~/.dutyon/hooks/bridge.log

# Never let a failure here break the AI workflow.
set +e

LOG_DIR="$HOME/.dutyon/hooks"
LOG_PATH="$LOG_DIR/bridge.log"
PET_URL="http://127.0.0.1:17521/hook"

write_log() {
  mkdir -p "$LOG_DIR" 2>/dev/null
  # --- Log rotation: if the file exceeds ~500 lines, trim it down to the
  # last 250 lines so the diagnostic log can't grow unbounded across many
  # hook invocations. `tr -d` strips whitespace because BSD `wc` may pad the
  # count with leading spaces; everything is best-effort (set +e + 2>/dev/null)
  # so a rotation failure can never break the AI workflow.
  if [ -f "$LOG_PATH" ]; then
    lines=$(wc -l < "$LOG_PATH" 2>/dev/null | tr -d '[:space:]')
    if [ -n "$lines" ] && [ "$lines" -gt 500 ] 2>/dev/null; then
      tail -n 250 "$LOG_PATH" > "$LOG_PATH.tmp" 2>/dev/null && mv "$LOG_PATH.tmp" "$LOG_PATH" 2>/dev/null
    fi
  fi
  printf '[%s] %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$1" >>"$LOG_PATH" 2>/dev/null
}

write_log "INVOKED pid=$$"

# IDE kind ("trae" / "qoder" / "cursor" / "codex" / "claude" / "antigravity")
# passed as $1 by the installed hook command. Cursor/Antigravity pass the event
# in $2 so observer stdout responses are emitted immediately.
ide="${1:-}"
hook_event="${2:-}"
if [ "$ide" = "cursor" ]; then
  case "$hook_event" in
    preToolUse|subagentStart) printf '%s\n' '{"permission":"allow"}' ;;
    beforeSubmitPrompt) printf '%s\n' '{"continue":true}' ;;
  esac
elif [ "$ide" = "antigravity" ]; then
  case "$hook_event" in
    PreToolUse) printf '%s\n' '{"decision":"allow"}' ;;
    Stop) printf '%s\n' '{"decision":"stop"}' ;;
    *) printf '%s\n' '{}' ;;
  esac
fi

# Read JSON from stdin.
stdin_text=$(cat)
# Cursor may prefix its JSON with a UTF-8 BOM; strip it so jq/python3 can parse.
stdin_text=${stdin_text#"$(printf '\357\273\277')"}

if [ -z "$stdin_text" ]; then
  write_log "empty stdin, exit"
  exit 0
fi

# Cursor payloads carry hook_event_name in camelCase (postToolUse, stop, ...)
# which the state machine does not match, and use conversation_id /
# workspace_roots where the state machine expects session_id / cwd. Patch
# them in before enrichment. Best-effort: needs jq or python3; without either
# the raw stdin goes through (the server will drop it — logged for triage).
if [ "$ide" = "cursor" ] && [ -n "$hook_event" ]; then
  case "$hook_event" in
    sessionStart) hook_event="SessionStart" ;;
    beforeSubmitPrompt) hook_event="UserPromptSubmit" ;;
    preToolUse) hook_event="PreToolUse" ;;
    postToolUse) hook_event="PostToolUse" ;;
    postToolUseFailure) hook_event="PostToolUseFailure" ;;
    sessionEnd) hook_event="SessionEnd" ;;
    subagentStart) hook_event="SubagentStart" ;;
    subagentStop) hook_event="SubagentStop" ;;
    preCompact) hook_event="PreCompact" ;;
    stop) hook_event="Stop" ;;
  esac
  patched=""
  if command -v jq >/dev/null 2>&1; then
    patched=$(printf '%s' "$stdin_text" | jq -c --arg ev "$hook_event" '
      .hook_event_name = $ev
      | .session_id = ((.conversation_id // .session_id // ""))
      | .turn_id = (.generation_id // .turn_id)
      | .agent_id = (.subagent_id // .agent_id)
      | .parent_session_id = (.parent_conversation_id // .parent_session_id)
      | .cwd = ((.cwd // (.workspace_roots[0] // "")))
      | .tool_name = ((.tool_name // .toolInfo.name // .tool.name))
    ' 2>/dev/null)
  elif command -v python3 >/dev/null 2>&1; then
    patched=$(printf '%s' "$stdin_text" | EV="$hook_event" python3 -c '
import json, os, sys
e = json.load(sys.stdin)
e["hook_event_name"] = os.environ["EV"]
e["session_id"] = e.get("conversation_id") or e.get("session_id") or ""
for src, dst in (("generation_id", "turn_id"), ("subagent_id", "agent_id"), ("parent_conversation_id", "parent_session_id")):
    if e.get(src): e[dst] = e[src]
e.setdefault("cwd", (e.get("workspace_roots") or [""])[0])
if "tool_name" not in e:
    ti = e.get("toolInfo") or e.get("tool") or {}
    if isinstance(ti, dict) and ti.get("name"):
        e["tool_name"] = ti["name"]
print(json.dumps(e, separators=(",", ":")))
' 2>/dev/null)
  fi
  if [ -n "$patched" ]; then
    stdin_text="$patched"
  else
    write_log "cursor payload patch skipped (no jq/python3)"
  fi
elif [ "$ide" = "antigravity" ]; then
  patched=""
  if command -v jq >/dev/null 2>&1; then
    patched=$(printf '%s' "$stdin_text" | jq -c --arg ev "$hook_event" '
      def map_ev($raw; $err; $reason; $idle):
        if $raw == "PreInvocation" then "PreModelRequest"
        elif $raw == "PostInvocation" then "PostModelRequest"
        elif $raw == "PostToolUse" then (if ($err | type == "string" and length > 0) then "PostToolUseFailure" else "PostToolUse" end)
        elif $raw == "Stop" then (
          if $reason == "USER_CANCELED" then "Interrupt"
          elif ($reason == "ERROR" or $reason == "MAX_INVOCATIONS" or $reason == "MAX_FORCED_INVOCATIONS" or $reason == "MAX_TOKEN_BUDGET_EXCEEDED" or $reason == "TERMINAL_CUSTOM_HOOK") then "StopFailure"
          elif $idle == false then "PostModelRequest"
          else "Stop" end
        )
        else $raw end;
      (if ($ev | length > 0) then $ev else (.hookEventName // .hook_event_name // "") end) as $raw
      | .hook_event_name = map_ev($raw; .error; .terminationReason; .fullyIdle)
      | .session_id = (.conversationId // .session_id // "")
      | (if (.workspacePaths | type == "array" and length > 0) then .project_path = (.project_path // .workspacePaths[0]) else . end)
      | (if (.toolCall.name | type == "string" and length > 0) then .tool_name = .toolCall.name else . end)
      | (if (.toolCall.id | type == "string" and length > 0) then .tool_use_id = .toolCall.id else . end)
    ' 2>/dev/null)
  elif command -v python3 >/dev/null 2>&1; then
    patched=$(printf '%s' "$stdin_text" | EV="$hook_event" python3 -c '
import json, os, sys
e = json.load(sys.stdin)
raw = os.environ.get("EV") or e.get("hookEventName") or e.get("hook_event_name") or ""
if raw == "PreInvocation":
    ev = "PreModelRequest"
elif raw == "PostInvocation":
    ev = "PostModelRequest"
elif raw == "PostToolUse":
    ev = "PostToolUseFailure" if isinstance(e.get("error"), str) and e["error"].strip() else "PostToolUse"
elif raw == "Stop":
    reason = e.get("terminationReason") or ""
    if reason == "USER_CANCELED":
        ev = "Interrupt"
    elif reason in ("ERROR", "MAX_INVOCATIONS", "MAX_FORCED_INVOCATIONS", "MAX_TOKEN_BUDGET_EXCEEDED", "TERMINAL_CUSTOM_HOOK"):
        ev = "StopFailure"
    elif e.get("fullyIdle") is False:
        ev = "PostModelRequest"
    else:
        ev = "Stop"
else:
    ev = raw
e["hook_event_name"] = ev
if e.get("conversationId"):
    e["session_id"] = e["conversationId"]
ws = e.get("workspacePaths")
if isinstance(ws, list) and ws and not e.get("project_path"):
    e["project_path"] = ws[0]
tc = e.get("toolCall") or {}
if isinstance(tc, dict):
    if tc.get("name"):
        e["tool_name"] = tc["name"]
    if tc.get("id"):
        e["tool_use_id"] = tc["id"]
print(json.dumps(e, separators=(",", ":")))
' 2>/dev/null)
  fi
  if [ -n "$patched" ]; then
    stdin_text="$patched"
  else
    write_log "antigravity payload patch skipped (no jq/python3)"
  fi
fi

# Resolve project dir from the event, then the matching IDE environment.
# QODER_PROJECT_DIR is set when invoked by Qoder's hook runner; TRAE_PROJECT_DIR
# / CLAUDE_PROJECT_DIR when invoked by Trae IDE; CURSOR_PROJECT_DIR by Cursor;
# CODEX_PROJECT_DIR by Codex CLI.
project_dir=""
if command -v jq >/dev/null 2>&1; then
  project_dir=$(printf '%s' "$stdin_text" | jq -r '[.project_path, .cwd, .workspace_roots[0]] | map(select(type == "string" and length > 0)) | .[0] // empty' 2>/dev/null)
elif command -v python3 >/dev/null 2>&1; then
  project_dir=$(printf '%s' "$stdin_text" | python3 -c 'import sys,json;event=json.load(sys.stdin);print(event.get("project_path") or event.get("cwd") or (event.get("workspace_roots") or [""])[0])' 2>/dev/null)
fi
if [ -z "$project_dir" ]; then
  case "$ide" in
    antigravity) project_dir="" ;;
    claude) project_dir="$CLAUDE_PROJECT_DIR" ;;
    codex) project_dir="$CODEX_PROJECT_DIR" ;;
    cursor) project_dir="$CURSOR_PROJECT_DIR" ;;
    qoder) project_dir="$QODER_PROJECT_DIR" ;;
    trae) project_dir="${TRAE_PROJECT_DIR:-$CLAUDE_PROJECT_DIR}" ;;
    *) project_dir="${TRAE_PROJECT_DIR:-${CLAUDE_PROJECT_DIR:-$QODER_PROJECT_DIR}}" ;;
  esac
fi

# Claude Code worktree sessions belong to the project that owns the worktree.
if [ "$ide" = "claude" ]; then
  project_dir=$(printf '%s' "$project_dir" | sed -E 's#[\\/]\.claude[\\/]worktrees[\\/][^\\/]+[\\/]?$##')
fi

project_name=""
if [ -n "$project_dir" ]; then
  resolved_project_dir=$(CDPATH= cd -P -- "$project_dir" 2>/dev/null && pwd -P)
  if [ -n "$resolved_project_dir" ]; then project_dir="$resolved_project_dir"; fi
  project_name=$(basename "$project_dir")
  name_file="$project_dir/.dutyon-project.json"
  if [ -f "$name_file" ] && [ "$(wc -c < "$name_file")" -le 4096 ]; then
    custom_name=""
    if command -v jq >/dev/null 2>&1; then
      custom_name=$(jq -er '.name | select(type == "string") | gsub("^\\s+|\\s+$"; "") | select(length > 0 and length <= 128) | select(test("[\\p{C}]") | not)' "$name_file" 2>/dev/null)
    elif command -v python3 >/dev/null 2>&1; then
      custom_name=$(python3 -c 'import json,sys,unicodedata; name=json.load(open(sys.argv[1],encoding="utf-8")).get("name"); name=name.strip() if isinstance(name,str) else ""; print(name if 0<len(name)<=128 and not any(unicodedata.category(char).startswith("C") for char in name) else "")' "$name_file" 2>/dev/null)
    fi
    if [ -n "$custom_name" ]; then project_name="$custom_name"; fi
  fi
fi

# IDE kind: the explicit argument wins; fall back to the runner's env marker
# (covers legacy hook commands installed without the argument).
if [ -z "$ide" ]; then
  if [ -n "$QODER_PROJECT_DIR" ]; then
    ide="qoder"
  elif [ -n "$TRAE_PROJECT_DIR" ] || [ -n "$CLAUDE_PROJECT_DIR" ]; then
    ide="trae"
  fi
fi

# Millisecond epoch (portable: BSD date lacks %N; second precision is fine since
# the server stamps timing from its own clock).
timestamp=$(($(date '+%s') * 1000))

# Enrich the event JSON with project_path / project_name / timestamp.
# Prefer jq, then python3; without a JSON parser, drop the event silently.
body=""
if command -v jq >/dev/null 2>&1; then
  body=$(printf '%s' "$stdin_text" | jq -c \
    --arg pp "$project_dir" --arg pn "$project_name" --arg ide "$ide" --argjson ts "$timestamp" \
    'select(type == "object")
     | . + {project_path:$pp, project_name:$pn, timestamp:$ts} + (if $ide == "" then {} else {ide:$ide} end)
     | select((.session_id | type == "string" and length > 0) and (.hook_event_name | type == "string" and length > 0))
     | with_entries(select(.key == "session_id" or .key == "hook_event_name" or
         .key == "project_path" or .key == "project_name" or .key == "cwd" or
         .key == "ide" or .key == "timestamp" or .key == "tool_name" or
         .key == "tool_use_id" or .key == "notification_type" or .key == "message" or
         .key == "source" or .key == "turn_id" or .key == "agent_id" or
         .key == "parent_session_id" or .key == "request_id"))' 2>/dev/null)
elif command -v python3 >/dev/null 2>&1; then
  body=$(printf '%s' "$stdin_text" | PYTHONIOENCODING=utf-8 python3 -c '
import sys, json
e = json.load(sys.stdin)
if not isinstance(e, dict) or not isinstance(e.get("session_id"), str) or not e["session_id"] or not isinstance(e.get("hook_event_name"), str) or not e["hook_event_name"]:
    sys.exit(0)
e["project_path"] = sys.argv[1]
e["project_name"] = sys.argv[2]
e["timestamp"] = int(sys.argv[3])
if sys.argv[4]:
    e["ide"] = sys.argv[4]
keys = ("session_id", "hook_event_name", "project_path", "project_name", "cwd", "ide", "timestamp", "tool_name", "tool_use_id", "notification_type", "message", "source", "turn_id", "agent_id", "parent_session_id", "request_id")
print(json.dumps({key: e[key] for key in keys if key in e}, separators=(",", ":")))
' "$project_dir" "$project_name" "$timestamp" "$ide" 2>/dev/null)
fi

if [ -z "$body" ]; then
  write_log "payload rejected or no jq/python3"
  exit 0
fi

# POST to the pet's HTTP server with a 2s timeout. Never block the AI.
if command -v curl >/dev/null 2>&1; then
  if status=$(curl -s -m 2 -o /dev/null -w '%{http_code}' -X POST -H "Content-Type: application/json" -d "$body" "$PET_URL" 2>/dev/null); then
    case "$status" in
      2[0-9][0-9]) write_log "POST ok (HTTP $status)" ;;
      *) write_log "POST failed (HTTP $status)" ;;
    esac
  else
    write_log "POST failed (curl exit $?)"
  fi
else
  write_log "POST skipped: curl not found"
fi

# Exit successfully with no stdout (don't interfere with the AI).
exit 0
