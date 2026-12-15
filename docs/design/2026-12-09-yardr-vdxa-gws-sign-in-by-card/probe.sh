#!/bin/sh
# Design yardr-vdxa, 2.3: the probes, in the order the document numbers them.
# Run as the yard user of a throwaway container made from the hosted image,
# after standin-setup.sh has run as root (README.txt). google-mint is the
# repository's packs/google-mail/google-mint, copied to $KIT beside this file.
# Every account here is made up and every Google answer is the stand-in's.
set -u
KIT=${KIT:-/tmp/kit}
PATH=$HOME/.local/bin:$PATH
export PATH
CID=111111111111-fakefake.apps.googleusercontent.com
CSEC=GOCSPX-fakefakefake
D=$(mktemp -d)

# gws_left counts the gws sign-ins still running.
gws_left() {
  n=0
  for p in /proc/[0-9]*; do
    [ "${p#/proc/}" = "$$" ] && continue
    case "$(tr '\0' ' ' <"$p/cmdline" 2>/dev/null)" in *"auth login -s"*) n=$((n+1)) ;; esac
  done
  echo "$n"
}
stop_gws() {
  for p in /proc/[0-9]*; do
    [ "${p#/proc/}" = "$$" ] && continue
    case "$(tr '\0' ' ' <"$p/cmdline" 2>/dev/null)" in *"auth login -s"*) kill "${p#/proc/}" 2>/dev/null ;; esac
  done
}
# port_in FILE waits for the port gws printed in redirect_uri.
port_in() {
  i=0
  while [ $i -lt 60 ]; do
    p=$(sed -n 's/.*redirect_uri=http:\/\/localhost:\([0-9][0-9]*\).*/\1/p' "$1" 2>/dev/null | head -n 1)
    [ -n "$p" ] && { echo "$p"; return; }
    i=$((i+1)); sleep 0.25
  done
}
cut_url() { sed 's/\(scope=\)[^&]*/\1…/; s/\(client_id=\)[^&]*/\1…/'; }
cut_values() { sed 's/\("[a-z_]*": "\)\(.\{6\}\)[^"]*"/\1\2…"/'; }
mintfor() {
  printf '{"inputs":{"GOOGLE_ACCOUNT":"%s"},"scope":"x"}' "$1" |
    env -i PATH="$PATH" HOME="$HOME" USER=yard LOGNAME=yard sh "$KIT/google-mint" 2>&1
  echo "(exit $?)"
}
# signin DIR ACCOUNT: a whole sign-in of ACCOUNT into the config directory DIR,
# the code replayed as a person's browser address would be.
signin() {
  n=$((n+1)); echo "$2" >/tmp/who; mkdir -p "$1" "$D/s$n"
  ( GOOGLE_WORKSPACE_CLI_CONFIG_DIR=$1 GOOGLE_WORKSPACE_CLI_CLIENT_ID=$CID GOOGLE_WORKSPACE_CLI_CLIENT_SECRET=$CSEC \
      setsid sh -c 'gws auth login -s gmail,drive,docs,slides,calendar,sheets </dev/null >"$0/out" 2>"$0/err"; echo $? >"$0/status"' "$D/s$n" ) &
  port=$(port_in "$D/s$n/err")
  curl -s --max-time 20 -o /dev/null "http://127.0.0.1:$port/?code=4/0Astandin&scope=x"
  i=0; while [ ! -s "$D/s$n/status" ] && [ $i -lt 60 ]; do i=$((i+1)); sleep 0.25; done
  echo "sign-in into $1 as $2: gws exit $(cat "$D/s$n/status")"
}
n=0
reset() { rm -rf "$HOME/.config/gws" "$HOME/.config/gws-accounts" /tmp/revoked; }

echo "== 2.3.1 install as the yard user"
if command -v gws >/dev/null 2>&1; then
  echo "gws is already installed: $(gws --version | head -n 1)"
else
  echo "-- npm install -g @googleworkspace/cli@0.22.5 (what install-gws runs on Linux)"
  npm install -g @googleworkspace/cli@0.22.5 2>&1 | grep -E 'EACCES|permissions|npm error path' | head -n 3
  echo "-- the same with --prefix ~/.local"
  npm install -g --prefix "$HOME/.local" @googleworkspace/cli@0.22.5 2>&1 | tail -n 1
fi
gws --version | head -n 1
SHIM=$(command -v gws)
GWS_REAL=$(dirname "$(readlink -f "$SHIM")")/bin/gws
echo "the shim $SHIM starts $GWS_REAL"

echo
echo "== 2.3.2 and 2.3.3 what gws auth login prints, listens on and answers"
reset; mkdir -p "$HOME/.config/gws"
echo ada@example.com >/tmp/who
GOOGLE_WORKSPACE_CLI_CLIENT_ID=$CID GOOGLE_WORKSPACE_CLI_CLIENT_SECRET=$CSEC \
  "$GWS_REAL" auth login -s drive </dev/null >"$D/o1" 2>"$D/e1" &
pid=$!
port=$(port_in "$D/e1")
echo "-- stdout so far: $(wc -c <"$D/o1") bytes. stderr:"
cut_url <"$D/e1" | sed 's/^/   /'
hex=$(printf '%04X' "$port")
echo "-- sockets listening on that port (local address, hex):"
awk -v h=":$hex" 'NR>1 && $4=="0A" && index($2,h) {print "   " $2}' /proc/net/tcp /proc/net/tcp6
echo "-- GET /favicon.ico:"
curl -s -i --max-time 5 "http://127.0.0.1:$port/favicon.ico" | sed -n '1p;$p' | sed 's/^/   /'
echo "-- GET /?error=access_denied:"
curl -s -i --max-time 5 "http://127.0.0.1:$port/?error=access_denied&state=x" | sed -n '1p;$p' | sed 's/^/   /'
echo "-- gws still waiting? $(kill -0 "$pid" 2>/dev/null && echo yes || echo no)"
echo "-- GET /?code=…:"
curl -s -i --max-time 20 "http://127.0.0.1:$port/?code=4/0AstandinCode&scope=x&authuser=0&prompt=consent" | sed -n '1p;$p' | sed 's/^/   /'
wait "$pid"; echo "-- gws exit status: $?"
echo "-- stdout:"; sed 's/^/   /' "$D/o1"
echo "-- stderr after the page:"; sed -n '5,$p' "$D/e1" | sed 's/^/   /'
echo "-- the token request the stand-in saw:"; grep '^TOKEN' /tmp/standin.log | tail -n 1 | sed 's/^/   /'

echo
echo "== 2.3.4 and 2.3.5 the client from two variables, and where the login went"
ls -l "$HOME/.config/gws" | sed -n '2,$p' | awk '{print "   " $1, $5, $9}'
echo "-- client_secret.json gws wrote (values cut):"; cut_values <"$HOME/.config/gws/client_secret.json" | sed 's/^/   /'
echo "-- no client at all:"
mkdir -p "$D/empty"; GOOGLE_WORKSPACE_CLI_CONFIG_DIR=$D/empty "$GWS_REAL" auth login -s drive </dev/null 2>&1 | sed -n '1,6p' | sed 's/^/   /'
echo "-- status and export with no backend variable, as the mint runs them:"
env -i PATH="$PATH" HOME="$HOME" gws auth status 2>&1 | grep -E 'Using|"user"|"token_valid"|"encryption_valid"|"keyring_backend"' | sed 's/^/   /'
env -i PATH="$PATH" HOME="$HOME" gws auth export --unmasked 2>/dev/null | cut_values | sed 's/^/   /'

echo
echo "== 2.3.6 the unchanged google-mint"
echo "-- the login just made is the default one:"; mintfor ada@example.com | sed 's/^/   /'
echo "-- bob signs in to a staging directory, which is moved into place:"
signin "$HOME/.config/gws-accounts/.staging" bob@example.com | sed 's/^/   /'
mv "$HOME/.config/gws-accounts/.staging" "$HOME/.config/gws-accounts/bob@example.com"
echo "   moved: $(ls -A "$HOME/.config/gws-accounts/bob@example.com" | grep -v -E '^(out|err|status)$' | tr '\n' ' ')"
echo "-- mint for bob, for ada and for cleo, who has none:"
for a in bob@example.com ada@example.com cleo@example.com; do mintfor "$a" | sed 's/^/   /'; done
echo "-- only a per-account login, no default one:"
reset
signin "$HOME/.config/gws-accounts/ada@example.com" ada@example.com | sed 's/^/   /'
mintfor ada@example.com | sed 's/^/   /'

echo
echo "== 2.3.7 a login that has lapsed (default login bob's, ada's in her directory)"
reset
signin "$HOME/.config/gws" bob@example.com | sed 's/^/   /'
signin "$HOME/.config/gws-accounts/.staging" ada@example.com | sed 's/^/   /'
mv "$HOME/.config/gws-accounts/.staging" "$HOME/.config/gws-accounts/ada@example.com"
echo "bob@example.com" >/tmp/revoked
echo "-- bob's refresh token revoked. gws auth status of the default login:"
env -i PATH="$PATH" HOME="$HOME" gws auth status 2>/dev/null | grep -E '"user"|"token_valid"|"token_error"|"has_refresh_token"' | sed 's/^/   /'
echo "-- mint for ada, whose own login is good, and for bob:"
for a in ada@example.com bob@example.com; do mintfor "$a" | sed 's/^/   /'; done
echo "ada@example.com" >/tmp/revoked
echo "-- ada's refresh token revoked instead. mint for ada:"
mintfor ada@example.com | sed 's/^/   /'
rm -f /tmp/revoked

echo
echo "== 2.3.8 stopping gws"
reset; mkdir -p "$HOME/.config/gws"
export GOOGLE_WORKSPACE_CLI_CLIENT_ID=$CID GOOGLE_WORKSPACE_CLI_CLIENT_SECRET=$CSEC
gws auth login -s drive </dev/null >"$D/o8" 2>"$D/e8" &
spid=$!; port_in "$D/e8" >/dev/null
kill "$spid"; wait "$spid" 2>/dev/null; sleep 1
echo "-- the node script stopped: gws still running: $(gws_left)"
stop_gws; sleep 1
"$GWS_REAL" auth login -s drive </dev/null >"$D/o8" 2>"$D/e8" &
rpid=$!; port_in "$D/e8" >/dev/null
kill "$rpid"; wait "$rpid" 2>/dev/null; sleep 1
echo "-- the real program stopped: gws still running: $(gws_left)"
unset GOOGLE_WORKSPACE_CLI_CLIENT_ID GOOGLE_WORKSPACE_CLI_CLIENT_SECRET

echo
echo "== 2.3.9 the login sketch against the real gws"
# scenario TITLE ACCOUNT EXPECT: the answers are the lines on stdin, @PORT@ for gws's port.
scenario() {
  title=$1; who=$2; expect=$3
  echo "-- $title"
  echo "$who" >/tmp/who
  W=$(mktemp -d); mkfifo "$W/in"; : >"$W/out"; : >"$W/errs"
  YARDR_LOGIN_ACCOUNT=$expect sh "$KIT/google-login-replay.sh" gmail,drive <"$W/in" >"$W/out" 2>"$W/errs" &
  lp=$!
  exec 7>"$W/in"
  cat >"$W/answers"
  sent=0; total=$(wc -l <"$W/answers"); seen=0; i=0
  while kill -0 $lp 2>/dev/null && [ $i -lt 200 ]; do
    i=$((i+1)); sleep 0.25
    prompts=$(grep -o 'Paste the [a-zA-Z ]*:' "$W/out" | wc -l)
    port=$(sed -n 's/.*redirect_uri=http:\/\/localhost:\([0-9]*\).*/\1/p' "$W/out" | head -n 1)
    while [ $seen -lt "$prompts" ] && [ $sent -lt "$total" ]; do
      sent=$((sent+1)); line=$(sed -n "${sent}p" "$W/answers")
      line=$(printf '%s' "$line" | sed "s|@PORT@|$port|g; s|@CID@|$CID|; s|@CSEC@|$CSEC|")
      printf '%s\n' "$line" >&7; seen=$((seen+1))
    done
    [ $sent -ge "$total" ] && [ $seen -ge "$prompts" ] && grep -q '^signed in\|signed in:' "$W/out" && break
  done
  exec 7>&-
  wait $lp; echo "   command exit: $?"
  echo "   stdout:"; sed 's/\(https:\/\/accounts[^ ]\{40\}\)[^ ]*/\1…/' "$W/out" | sed 's/^/      /'; echo
  echo "   stderr:"; sed 's/^/      /' "$W/errs"
  echo "   gws left running: $(gws_left); staging directories left: $(ls -A "$HOME/.config/gws-accounts" 2>/dev/null | grep -c '^\.signin')"
}
reset
scenario "first sign-in, no client yet: the client ID and secret, then the whole address" ada@example.com "" <<'ANS'
@CID@
@CSEC@
http://localhost:@PORT@/?code=4/0AstandinCode&scope=email%20profile&authuser=0&prompt=consent
ANS
echo "   the login is in: $(ls -A "$HOME/.config/gws" | tr '\n' ' ')"
scenario "second account, client held: another port, a declined page, then a bare code" bob@example.com "" <<'ANS'
http://localhost:1/?code=4/0Awrong
http://localhost:@PORT@/?error=access_denied
4/0AstandinCodeTwo
ANS
echo "   gws-accounts holds: $(ls -A "$HOME/.config/gws-accounts" | tr '\n' ' ')"
scenario "the wrong Google account: cleo signs in, and the sign-in was for ada" cleo@example.com ada@example.com <<'ANS'
http://localhost:@PORT@/?code=4/0AstandinCodeThree
ANS
echo "   gws-accounts holds: $(ls -A "$HOME/.config/gws-accounts" | tr '\n' ' ')"
scenario "stdin closes at the first prompt" ada@example.com "" </dev/null
echo "-- the script is stopped by a signal while gws waits for the redirect"
rm -f /tmp/p.in; mkfifo /tmp/p.in
( sleep 40 >/tmp/p.in & ) 2>/dev/null
sh "$KIT/google-login-replay.sh" gmail </tmp/p.in >/tmp/p.out 2>/tmp/p.err &
lp=$!
i=0; while ! grep -q 'accounts.google.com' /tmp/p.out 2>/dev/null && [ $i -lt 40 ]; do i=$((i+1)); sleep 0.25; done
echo "   while it waits: gws running $(gws_left)"
kill -TERM $lp; wait $lp 2>/dev/null; echo "   script exit $?"
sleep 1
echo "   after: gws running $(gws_left); staging directories left: $(ls -A "$HOME/.config/gws-accounts" 2>/dev/null | grep -c '^\.signin')"
rm -f /tmp/p.in /tmp/p.out /tmp/p.err
reset
