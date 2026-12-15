#!/bin/sh
# Design yardr-vdxa, 2.3.2: the scopes gws asks for one service at a time. For
# each service word it starts gws's sign-in in a throwaway config directory with
# a made-up client, reads the scopes of the page it prints, and stops it by pid.
# Nothing is sent to Google: gws prints the page and waits on its own loopback.
# Run as `sh probe-scopes.sh <an empty directory>` wherever gws is installed.
S=${1:?an empty directory to work in}
GWS=${GWS:-gws}
for svc in gmail drive docs slides calendar sheets; do
  d=$S/home-$svc
  mkdir -p "$d/cfg"
  env -i PATH="$PATH" HOME="$d" GOOGLE_WORKSPACE_CLI_CONFIG_DIR="$d/cfg" \
    GOOGLE_WORKSPACE_CLI_CLIENT_ID=111111111111-fakefake.apps.googleusercontent.com \
    GOOGLE_WORKSPACE_CLI_CLIENT_SECRET=GOCSPX-fakefakefake \
    "$GWS" auth login -s "$svc" </dev/null >"$d/out" 2>"$d/err" &
  pid=$!
  i=0
  while [ $i -lt 40 ] && ! grep -q 'accounts.google.com' "$d/err" 2>/dev/null; do i=$((i+1)); sleep 0.25; done
  url=$(grep -m1 'accounts.google.com' "$d/err")
  kill "$pid" 2>/dev/null
  wait "$pid" 2>/dev/null
  scope=$(printf '%s' "$url" | sed -n 's/.*scope=\([^&]*\).*/\1/p' | sed 's/%20/ /g; s/%3A/:/g; s/%2F/\//g; s/+/ /g')
  printf '%-9s %s\n' "$svc" "$scope"
done
