#!/bin/sh
# Design yardr-vdxa, 3.2 and 3.5: the login command a Google connector would
# bring, as a sketch and not the build. It turns gws's browser sign-in into the
# shape yardr's led login reads: one line for the page to open, one prompt line
# that waits for a pasted line, and between them the replay of the pasted
# address to gws's loopback listener. It shows what the pieces do against a
# real gws 0.22.5 and the stand-in Google of this directory (README.txt).
set -u
services=${1:-gmail,drive}
expect=${YARDR_LOGIN_ACCOUNT:-}
work=$(mktemp -d)
stage=$HOME/.config/gws-accounts/.signin.$$
mkdir -p "$stage"; chmod 700 "$stage"
gwspid=
cleanup() {
  # What is stopped is the listener itself: see the choice of the program below.
  [ -n "$gwspid" ] && kill "$gwspid" 2>/dev/null
  rm -rf "$work" "$stage"
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP
die() { echo "google-login: $*" >&2; exit 1; }

# Each prompt has no newline, and each answer is followed by one (the echo):
# a pipe shows nothing of the answer, and the leader hands over a prompt once a
# line, so a second prompt on the first one's line would never be said.
# The client: the one the yard already holds, else asked for.
if [ -f "$HOME/.config/gws/client_secret.json" ]; then
  cp "$HOME/.config/gws/client_secret.json" "$stage/client_secret.json"
else
  printf 'Paste the OAuth client ID:'; read -r cid || die "stdin closed before the client ID was given"; echo
  printf 'Paste the OAuth client secret:'; read -r csec || die "stdin closed before the client secret was given"; echo
  case $cid in *[!A-Za-z0-9._-]*|'') die "that is no client ID" ;; esac
  case $csec in *[!A-Za-z0-9._-]*|'') die "that is no client secret" ;; esac
  export GOOGLE_WORKSPACE_CLI_CLIENT_ID=$cid GOOGLE_WORKSPACE_CLI_CLIENT_SECRET=$csec
fi

# gws installed with npm is a node script that starts the real program and
# waits: stopping the script leaves the real one listening, which a probe
# showed, so the real one is started where the script's directory holds it.
gws=$(command -v gws) || die "gws is not on PATH"
if head -c 2 "$gws" | grep -q '#!'; then
  real=$(dirname "$(readlink -f "$gws")")/bin/gws
  [ -x "$real" ] && gws=$real
fi
GOOGLE_WORKSPACE_CLI_CONFIG_DIR=$stage "$gws" auth login -s "$services" </dev/null >"$work/out" 2>"$work/err" &
gwspid=$!
i=0; url=; port=
while [ $i -lt 60 ] && [ -z "$port" ]; do
  url=$(sed -n 's/^ *\(https:\/\/accounts\.google\.com\/[^ ]*\)$/\1/p' "$work/err" | head -n 1)
  port=$(printf '%s' "$url" | sed -n 's/.*redirect_uri=http:\/\/localhost:\([0-9][0-9]*\).*/\1/p')
  i=$((i+1)); [ -z "$port" ] && sleep 0.25
done
[ -n "$port" ] || die "gws printed no page to sign in on: $(tail -n 2 "$work/err" | tr '\n' ' ')"
printf '%s\n' "$url"

tries=0
while [ $tries -lt 4 ]; do
  tries=$((tries+1))
  printf 'Paste the address your browser could not open:'
  read -r pasted || die "stdin closed before an address was pasted"; echo
  pasted=$(printf '%s' "$pasted" | tr -d '[:space:]')
  case $pasted in
    4/*) code=$pasted; err= ;;
    http://localhost:"$port"/*|http://127.0.0.1:"$port"/*|http://localhost:"$port"\?*)
      q=${pasted#*\?}; q=${q%%#*}
      code=; err=
      for kv in $(printf '%s' "$q" | tr '&' ' '); do
        case $kv in code=*) code=${kv#code=} ;; error=*) err=${kv#error=} ;; esac
      done ;;
    http*://*) echo "google-login: that address is not this sign-in's: it should start http://localhost:$port/" >&2; continue ;;
    *) echo "google-login: that is no address or code" >&2; continue ;;
  esac
  if [ -n "$err" ]; then echo "google-login: Google said $err (did you decline?): open the page again and approve" >&2; continue; fi
  case $code in ''|*[!A-Za-z0-9%/_.~-]*) echo "google-login: the address holds no code" >&2; continue ;; esac
  printf 'url = "http://127.0.0.1:%s/?code=%s"\n' "$port" "$code" | curl -s --max-time 20 -o /dev/null -K - || die "could not reach gws on this machine"
  # gws answers 200 before it asks Google to exchange the code: its end tells.
  i=0; while kill -0 "$gwspid" 2>/dev/null && [ $i -lt 120 ]; do i=$((i+1)); sleep 0.25; done
  if kill -0 "$gwspid" 2>/dev/null; then die "gws did not finish after the address was given"; fi
  wait "$gwspid"; rc=$?; gwspid=
  if [ $rc -ne 0 ]; then
    msg=$(sed -n 's/^error\[auth\]: //p' "$work/err" | head -n 1)
    die "Google did not take the sign-in: ${msg:-gws exit $rc}"
  fi
  user=$(GOOGLE_WORKSPACE_CLI_CONFIG_DIR=$stage "$gws" auth status 2>/dev/null | sed -n 's/.*"user": *"\([^"]*\)".*/\1/p' | head -n 1)
  [ -n "$user" ] || die "gws signed in but names no account"
  if [ -n "$expect" ] && [ "$user" != "$expect" ]; then die "you signed in as $user, and this sign-in is for $expect: nothing was kept"; fi
  if [ ! -f "$HOME/.config/gws/credentials.enc" ] && [ ! -f "$HOME/.config/gws/credentials.json" ]; then
    mkdir -p "$HOME/.config/gws"; cp -p "$stage"/.encryption_key "$stage"/credentials.enc "$stage"/client_secret.json "$HOME/.config/gws/" 2>/dev/null || die "could not keep the login"
    dest=$HOME/.config/gws
  else
    dest=$HOME/.config/gws-accounts/$user; rm -rf "$dest"; mv "$stage" "$dest" && stage=$work/gone
  fi
  echo "signed in: $user ($dest)"
  exit 0
done
die "no usable address was pasted"
