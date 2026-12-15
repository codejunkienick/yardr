#!/bin/sh
# Design yardr-vdxa, 2.3.10 to 2.3.13: the probes of the sign-in that is its
# own OAuth client, in the order the document numbers them. Run as the yard user
# of a throwaway container made from the hosted image, after standin-setup.sh
# has run as root and gws 0.22.5 is installed under ~/.local (README.txt).
# google-mint is the repository's packs/google-mail/google-mint, copied to $KIT
# beside this file. Every account here is made up and every Google answer is
# the stand-in's, which enforces PKCE as Google does for a code issued with a
# challenge (standin-google.js).
set -u
KIT=${KIT:-/tmp/kit}
PATH=$HOME/.local/bin:$PATH
export PATH
command -v gws >/dev/null 2>&1 || npm install -g --prefix "$HOME/.local" @googleworkspace/cli@0.22.5 >/dev/null 2>&1
CID=111111111111-fakefake.apps.googleusercontent.com
CSEC=GOCSPX-fakefakefake
D=$(mktemp -d)
SHIM=$(command -v gws)
GWS_REAL=$(dirname "$(readlink -f "$SHIM")")/bin/gws
reset() { rm -rf "$HOME/.config/gws" "$HOME/.config/gws-accounts" /tmp/revoked /tmp/challenge /tmp/redirect /tmp/scopes; }
tokens() { grep -c '^TOKEN' /tmp/standin.log; }
# gws_own_login ACCOUNT: gws's own sign-in of ACCOUNT into the default directory,
# the code replayed to its listener as a person's browser address would be.
gws_own_login() {
  echo "$1" >/tmp/who; mkdir -p "$HOME/.config/gws"
  GOOGLE_WORKSPACE_CLI_CLIENT_ID=$CID GOOGLE_WORKSPACE_CLI_CLIENT_SECRET=$CSEC \
    "$GWS_REAL" auth login -s drive </dev/null >"$D/ownout" 2>"$D/ownerr" &
  gpid=$!; i=0; gport=
  while [ $i -lt 60 ] && [ -z "$gport" ]; do
    gport=$(sed -n 's/.*redirect_uri=http:\/\/localhost:\([0-9][0-9]*\).*/\1/p' "$D/ownerr" 2>/dev/null | head -n 1)
    i=$((i+1)); [ -z "$gport" ] && sleep 0.25
  done
  curl -s --max-time 20 -o /dev/null "http://127.0.0.1:$gport/?code=4/0AstandinGws$1&scope=x"; wait "$gpid"
}
cut_values() { sed 's/\("[a-z_]*": "\)\(.\{6\}\)[^"]*"/\1\2…"/'; }
mintfor() {
  printf '{"inputs":{"GOOGLE_ACCOUNT":"%s"},"scope":"x"}' "$1" |
    env -i PATH="$PATH" HOME="$HOME" USER=yard LOGNAME=yard sh "${MINT:-$KIT/google-mint}" 2>&1
  echo "(exit $?)"
}

echo "== 2.3.10 what gws's own sign-in sends"
reset; mkdir -p "$HOME/.config/gws"
echo ada@example.com >/tmp/who
GOOGLE_WORKSPACE_CLI_CLIENT_ID=$CID GOOGLE_WORKSPACE_CLI_CLIENT_SECRET=$CSEC \
  "$GWS_REAL" auth login -s drive </dev/null >"$D/o10" 2>"$D/e10" &
pid=$!
i=0; port=
while [ $i -lt 60 ] && [ -z "$port" ]; do
  port=$(sed -n 's/.*redirect_uri=http:\/\/localhost:\([0-9][0-9]*\).*/\1/p' "$D/e10" 2>/dev/null | head -n 1)
  i=$((i+1)); [ -z "$port" ] && sleep 0.25
done
before=$(tokens)
for k in state code_challenge code_challenge_method; do
  printf -- '-- the page has %s: ' "$k"; grep -q "[?&]$k=" "$D/e10" && echo yes || echo no
done
curl -s --max-time 20 -o /dev/null "http://127.0.0.1:$port/?code=4/0AstandinGws&scope=x"
wait "$pid"; echo "-- gws exit status: $?"
echo "-- the token request the stand-in saw, fields and cut values:"
tail -n +"$((before+1))" /tmp/standin.log | grep '^TOKEN' | tail -n 1 | sed 's/^/   /'
printf -- '-- the request has code_verifier: '; tail -n 1 /tmp/standin.log | grep -q code_verifier && echo yes || echo no
reset

echo
echo "== 2.3.11 the sketch, google-login.sh, against the real gws and the stand-in"
# play_google PAGE: the probe plays Google's authorization step. It reads the
# page the sketch printed, and tells the stand-in the page's challenge, redirect
# address and scopes, as Google holds them for the code it issues.
play_google() {
  page=$1
  STATE=$(printf '%s' "$page" | sed -n 's/.*[?&]state=\([^&]*\).*/\1/p')
  PORT=$(printf '%s' "$page" | sed -n 's/.*redirect_uri=http%3A%2F%2F127.0.0.1%3A\([0-9]*\).*/\1/p')
  printf '%s' "$page" | sed -n 's/.*[?&]code_challenge=\([^&]*\).*/\1/p' >/tmp/challenge
  printf 'http://127.0.0.1:%s' "$PORT" >/tmp/redirect
  granted=$(printf '%s' "$page" | sed -n 's/.*[?&]scope=\([^&]*\).*/\1/p' | sed 's/%20/ /g; s/%3A/:/g; s/%2F/\//g')
  [ -n "${UNTICK:-}" ] && granted=$(printf '%s' "$granted" | sed 's|https://www.googleapis.com/auth/gmail.modify||; s/  */ /g')
  printf '%s' "$granted" >/tmp/scopes
}
# scenario TITLE ACCOUNT EXPECT: the answers are the lines on stdin, where @PORT@,
# @STATE@, @CID@ and @CSEC@ stand for what the sketch printed or the probe holds,
# and @CODE@ for a code that no sign-in has used (the stand-in takes each once).
# ACCOUNT is who signs in at Google, and EXPECT who the sign-in is for.
scenario() {
  title=$1; who=$2; expect=$3
  echo "-- $title"
  echo "$who" >/tmp/who
  # The client's two answers come before the page does, so these are empty then.
  NC=$((${NC:-0}+1)); PORT=; STATE=
  base=$(wc -l </tmp/standin.log)
  W=$(mktemp -d); mkfifo "$W/in"; : >"$W/out"; : >"$W/errs"
  YARDR_LOGIN_ACCOUNT=$expect sh "$KIT/google-login.sh" ${SERVICES:-gmail drive} <"$W/in" >"$W/out" 2>"$W/errs" &
  lp=$!
  exec 7>"$W/in"
  cat >"$W/answers"
  sent=0; total=$(wc -l <"$W/answers"); seen=0; i=0; played=0
  while kill -0 $lp 2>/dev/null && [ $i -lt 240 ]; do
    i=$((i+1)); sleep 0.25
    page=$(grep -m1 '^https://accounts.google.com/' "$W/out")
    if [ -n "$page" ] && [ $played -eq 0 ]; then
      played=1; play_google "$page"
      if [ -n "${THIEF:-}" ]; then
        echo "   a thief holds the code, the client ID, the client secret and the redirect address, and no verifier:"
        for v in "" "code_verifier=notTheVerifierOfThisPageNotTheVerifierOfThisPage1"; do
          printf '   - %s: ' "${v:-no code_verifier}"
          printf 'grant_type=authorization_code&code=4%%2F0AstandinThief&client_id=%s&client_secret=%s&redirect_uri=http%%3A%%2F%%2F127.0.0.1%%3A%s&%s' "$CID" "$CSEC" "$PORT" "$v" |
            curl -s -w ' (%{http_code})\n' -d @- https://oauth2.googleapis.com/token
        done
      fi
    fi
    prompts=$(grep -o 'Paste the [a-zA-Z ]*:' "$W/out" | wc -l)
    # With no answer to give, a prompt is where stdin closes.
    if [ "$total" -eq 0 ] && [ "$prompts" -ge 1 ]; then exec 7>&-; fi
    while [ $seen -lt "$prompts" ] && [ $sent -lt "$total" ]; do
      sent=$((sent+1)); line=$(sed -n "${sent}p" "$W/answers")
      line=$(printf '%s' "$line" | sed "s|@PORT@|$PORT|g; s|@STATE@|$STATE|g; s|@CID@|$CID|; s|@CSEC@|$CSEC|; s|@CODE@|4%2F0AstandinCode$NC|")
      printf '%s\n' "$line" >&7; seen=$((seen+1))
    done
    [ $sent -ge "$total" ] && [ $seen -ge "$prompts" ] && grep -q 'signed in:' "$W/out" && break
  done
  exec 7>&-
  wait $lp; echo "   command exit: $?"
  echo "   the page it printed (values cut):"
  grep -m1 '^https://accounts.google.com/' "$W/out" | sed 's/\(client_id=\)[^&]*/\1…/; s/\(scope=\)[^&]*/\1…/; s/\(state=\)\(.\{6\}\)[^&]*/\1\2…/; s/\(code_challenge=\)\(.\{6\}\)[^&]*/\1\2…/' | sed 's/^/      /'
  echo "   the rest of its stdout:"; grep -v '^https://accounts.google.com/' "$W/out" | sed 's/^/      /'; echo
  echo "   stderr:"; sed 's/^/      /' "$W/errs"
  echo "   what the stand-in saw:"; tail -n +"$((base+1))" /tmp/standin.log | grep -E '^(TOKEN|PKCE)' | sed 's/^/      /'
  echo "   token requests made: $(tail -n +"$((base+1))" /tmp/standin.log | grep -c '^TOKEN')"
  echo "   staging directories left: $(ls -A "$HOME/.config/gws-accounts" 2>/dev/null | grep -c '^\.signin')"
  rm -rf "$W"; rm -f /tmp/challenge /tmp/redirect /tmp/scopes
}
reset
ADDR='http://127.0.0.1:@PORT@/?state=@STATE@&code=@CODE@&scope=email%20profile&authuser=0&prompt=consent'
scenario "first sign-in, no client yet: the client ID, the client secret, then the whole address" ada@example.com ada@example.com <<ANS
@CID@
@CSEC@
$ADDR
ANS
echo "   ~/.config/gws holds: $(ls -A "$HOME/.config/gws" | tr '\n' ' ')"
ls -l "$HOME/.config/gws" | sed -n '2,$p' | awk '{print "      " $1, $9}'
scenario "second account, client held: another page's state, another port, a declined page, then a bare code" bob@example.com "" <<'ANS'
http://127.0.0.1:@PORT@/?state=AAAAAAAAAAAAAAAAAAAAAAAA&code=4%2F0AstandinTwo
http://127.0.0.1:1/?state=@STATE@&code=4%2F0AstandinTwo
http://127.0.0.1:@PORT@/?error=access_denied&state=@STATE@
4/0AstandinTwoBare
ANS
echo "   ~/.config/gws-accounts holds: $(ls -A "$HOME/.config/gws-accounts" | tr '\n' ' ')"
THIEF=1 scenario "a thief has the code, the client and the redirect address; the person then pastes" cleo@example.com cleo@example.com <<'ANS'
http://127.0.0.1:@PORT@/?state=@STATE@&code=4%2F0AstandinThief&scope=email
ANS
scenario "the wrong Google account: cleo signs in, and the sign-in was for dan" cleo@example.com dan@example.com <<'ANS'
http://127.0.0.1:@PORT@/?state=@STATE@&code=4%2F0AstandinFour
ANS
echo "   ~/.config/gws-accounts holds: $(ls -A "$HOME/.config/gws-accounts" | tr '\n' ' ')"
UNTICK=1 scenario "a scope left unticked on Google's page: the answer lacks Gmail" dan@example.com dan@example.com <<'ANS'
http://127.0.0.1:@PORT@/?state=@STATE@&code=4%2F0AstandinFive
ANS
scenario "stdin closes at the paste prompt" ada@example.com "" </dev/null
echo "-- the script is stopped by a signal while it waits for the paste"
rm -f /tmp/p.in; mkfifo /tmp/p.in
( sleep 40 >/tmp/p.in & ) 2>/dev/null
sh "$KIT/google-login.sh" gmail </tmp/p.in >/tmp/p.out 2>/tmp/p.err &
lp=$!
i=0; while ! grep -q 'accounts.google.com' /tmp/p.out 2>/dev/null && [ $i -lt 40 ]; do i=$((i+1)); sleep 0.25; done
kill -TERM $lp; wait $lp 2>/dev/null; echo "   script exit $?"
sleep 1
echo "   staging directories left: $(ls -A "$HOME/.config/gws-accounts" 2>/dev/null | grep -c '^\.signin')"
rm -f /tmp/p.in /tmp/p.out /tmp/p.err
echo "-- the sketch's own syntax under dash and under bash as sh:"
dash -n "$KIT/google-login.sh" && echo "   dash -n: ok"
command -v bash >/dev/null && bash --posix -n "$KIT/google-login.sh" && echo "   bash --posix -n: ok"

echo "-- the same account signing in again replaces the default login (3.5, rule 2)"
reset
scenario "ada signs in, and again: the default login is her own plain one" ada@example.com ada@example.com <<ANS >/dev/null 2>&1
@CID@
@CSEC@
$ADDR
ANS
scenario "ada again" ada@example.com ada@example.com <<ANS
$ADDR
ANS
echo "   ~/.config/gws holds: $(ls -A "$HOME/.config/gws" | tr '\n' ' '); ~/.config/gws-accounts holds: $(ls -A "$HOME/.config/gws-accounts" 2>/dev/null | tr '\n' ' ')"
reset; gws_own_login ada@example.com
echo "-- the default login made by gws itself, encrypted: $(ls -A "$HOME/.config/gws" | tr '\n' ' ')"
scenario "ada signs in again over it" ada@example.com ada@example.com <<ANS
$ADDR
ANS
echo "   ~/.config/gws holds: $(ls -A "$HOME/.config/gws" | tr '\n' ' '); ~/.config/gws-accounts holds: $(ls -A "$HOME/.config/gws-accounts" 2>/dev/null | tr '\n' ' ')"
env -i PATH="$PATH" HOME="$HOME" gws auth status 2>/dev/null | grep -E '"storage"|"user"|"token_valid"' | sed 's/^/   /'

echo
echo "== 2.3.12 gws on the plaintext login the sketch wrote"
reset
scenario "a login to look at" ada@example.com ada@example.com <<ANS >/dev/null 2>&1
@CID@
@CSEC@
$ADDR
ANS
echo "-- the default directory holds: $(ls -A "$HOME/.config/gws" | tr '\n' ' ')"
echo "-- gws auth status, as the mint runs it:"
env -i PATH="$PATH" HOME="$HOME" gws auth status 2>/dev/null | grep -E '"storage"|"plain_credentials"|"user"|"token_valid"|"has_refresh_token"|"auth_method"' | sed 's/^/   /'
echo "-- gws auth export --unmasked, as the mint runs it:"
env -i PATH="$PATH" HOME="$HOME" gws auth export --unmasked >"$D/exp" 2>&1; rc=$?
cut_values <"$D/exp" | sed 's/^/   /'; echo "   (gws exit $rc)"

echo
echo "== 2.3.13 the mint, unchanged and with the fallback"
echo "-- the unchanged mint, for the plaintext login:"; mintfor ada@example.com | sed 's/^/   /'
mkdir -p "$D/m" && cp "$KIT/google-mint" "$D/m/google-mint" && (cd "$D/m" && git apply "$KIT/google-mint-plain.diff") && echo "-- the fallback applied: $(diff -u "$KIT/google-mint" "$D/m/google-mint" | grep -c '^+[^+]') lines added, $(diff -u "$KIT/google-mint" "$D/m/google-mint" | grep -c '^-[^-]') removed"
MINT=$D/m/google-mint
export MINT
echo "-- the mint with the fallback, for the plaintext login:"; mintfor ada@example.com | sed 's/\("token":"\)\(.\{8\}\)[^"]*/\1\2…/; s/^/   /'
echo "-- bob signs in with the default login ada's, so his is a per-account plaintext login, and both mint:"
scenario "bob signs in" bob@example.com bob@example.com <<ANS >/dev/null 2>&1
$ADDR
ANS
echo "   ~/.config/gws-accounts holds: $(ls -A "$HOME/.config/gws-accounts" | tr '\n' ' ')"
for a in bob@example.com ada@example.com; do mintfor "$a" | sed 's/\("token":"\)\(.\{8\}\)[^"]*/\1\2…/; s/^/   /'; done
echo "-- a login that gws itself made (encrypted), through the mint with the fallback:"
reset; gws_own_login cleo@example.com
echo "   files: $(ls -A "$HOME/.config/gws" | tr '\n' ' ')"
mintfor cleo@example.com | sed 's/\("token":"\)\(.\{8\}\)[^"]*/\1\2…/; s/^/   /'
echo "-- and the unchanged mint, for the same login:"; MINT=$KIT/google-mint mintfor cleo@example.com | sed 's/\("token":"\)\(.\{8\}\)[^"]*/\1\2…/; s/^/   /'
reset
