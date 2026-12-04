#!/bin/sh
# Write window.__LLM_ROUTER_DASHBOARD__ before nginx starts.
# LLM_ROUTER_DASHBOARD_API_BASE_URL:
#   unset  -> no override; the build-time picker config applies
#   ""     -> same origin
#   URL    -> that router, picker hidden
set -e

CONFIG="/usr/share/nginx/html/llm-router-dashboard-config.js"

if [ -n "${LLM_ROUTER_DASHBOARD_API_BASE_URL+x}" ]; then
  printf 'window.__LLM_ROUTER_DASHBOARD__ = %s;\n' \
    "$(jq -cn --arg u "$LLM_ROUTER_DASHBOARD_API_BASE_URL" '{apiBaseUrl: $u}')" >"$CONFIG"
else
  printf 'window.__LLM_ROUTER_DASHBOARD__ = {};\n' >"$CONFIG"
fi

exec /docker-entrypoint.sh "$@"
