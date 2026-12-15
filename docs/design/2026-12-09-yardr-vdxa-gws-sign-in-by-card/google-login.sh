#!/bin/sh
# Design yardr-vdxa, 3.2 and 3.5: the login command a Google connector would
# bring, as a sketch and not the build. It does the OAuth code flow of Google's
# page for installed apps itself, since gws sends neither a state nor a PKCE
# challenge (2.3.10). The page it prints carries a random state and the S256
# challenge of a verifier that never leaves this process. The address a person
# pastes back must carry that state, and the code in it is exchanged here, with
# the verifier, by curl: a code that has been seen anywhere else is no use
# without the verifier. gws is run once, at the end, to prove that it reads the
# login written here and to name the account.
#
# It prints what yardr's led login reads: the page on a line of its own, each
# prompt on a line with no newline, and one line when it is done. Its arguments
# are the services, one word each. YARDR_LOGIN_ACCOUNT is the address the
# sign-in is for, if known. GOOGLE_TOKEN_ENDPOINT is google-mint's own override
# for a test stand-in, and is allowed on loopback alone.
#
# Two switches exist for the proof by hand (PROOF.md) and the build has neither.
# They are inert unless set. GOOGLE_LOGIN_PROOF prints, on stderr and behind
# "proof: ", what Google answered that is no secret: the names in the pasted
# address, the names and the scope of its token answer, the length of the
# refresh token, and its words when it refuses. GOOGLE_LOGIN_PROOF_THIEF makes
# the first exchange of a run carry a verifier that is not this page's, as a
# thief's would, so that a run shows whether Google holds the page's challenge.
set -u
umask 077
expect=${YARDR_LOGIN_ACCOUNT:-}
endpoint=${GOOGLE_TOKEN_ENDPOINT:-https://oauth2.googleapis.com/token}
die() { echo "google-login: $*" >&2; exit 1; }

# first <text> <key> is the value of the first "key": "value" in text, as in
# google-mint: Google's answers and gws's hold no escaped quote.
first() {
  printf '%s' "$1" | grep -o "\"$2\"[[:space:]]*:[[:space:]]*\"[^\"]*\"" |
    head -n 1 | sed 's/^[^:]*:[[:space:]]*"//;s/"$//'
}
# enc <text> is text as a query value, for the characters a scope, an address
# and a redirect hold.
enc() { printf '%s' "$1" | sed -e 's/%/%25/g' -e 's/:/%3A/g' -e 's|/|%2F|g' -e 's/ /%20/g' -e 's/@/%40/g' -e 's/+/%2B/g'; }
b64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }
# The rest of these helpers are the proof's alone (see the header): the number
# and the true or false of the first "key": value in text, "" when there is
# none; what Google said, cut to plain words; and a line behind "proof: ".
num() { printf '%s' "$1" | grep -o "\"$2\"[[:space:]]*:[[:space:]]*[0-9][0-9]*" | head -n 1 | sed 's/.*:[[:space:]]*//'; }
flag() { printf '%s' "$1" | grep -o "\"$2\"[[:space:]]*:[[:space:]]*[a-z]*" | head -n 1 | sed 's/.*:[[:space:]]*//'; }
words() { LC_ALL=C tr -cd 'A-Za-z0-9 .,_:/-' | head -c 600; }
proof() { [ -z "${GOOGLE_LOGIN_PROOF:-}" ] || echo "proof: $*" >&2; }

if [ "$endpoint" != "https://oauth2.googleapis.com/token" ]; then
  case $endpoint in
    http://127.0.0.1:*) p=${endpoint#http://127.0.0.1:}; case $p in ''|*[!0-9]*) die "GOOGLE_TOKEN_ENDPOINT is only allowed for a loopback test endpoint" ;; esac ;;
    *) die "GOOGLE_TOKEN_ENDPOINT is only allowed for a loopback test endpoint" ;;
  esac
fi
case $expect in *[!A-Za-z0-9._@+-]*) die "YARDR_LOGIN_ACCOUNT is no address" ;; esac
command -v openssl >/dev/null 2>&1 || die "needs openssl on PATH, for the code challenge"
command -v curl >/dev/null 2>&1 || die "needs curl on PATH, for the token exchange"
if [ -n "${GWS_BIN:-}" ]; then gws=$GWS_BIN; elif command -v gws >/dev/null 2>&1; then gws=gws; elif [ -x "$HOME/.local/bin/gws" ]; then gws=$HOME/.local/bin/gws; else die "needs gws on PATH or in ~/.local/bin"; fi

# The services are the connectors' and the scopes are the ones gws asks for
# them (2.3.2), so the grant is the one `gws auth login -s` would make.
scopes=
for w in "$@"; do
  case $w in
    gmail) s=https://www.googleapis.com/auth/gmail.modify ;;
    drive) s=https://www.googleapis.com/auth/drive ;;
    docs) s=https://www.googleapis.com/auth/documents ;;
    slides) s=https://www.googleapis.com/auth/presentations ;;
    calendar) s=https://www.googleapis.com/auth/calendar ;;
    sheets) s=https://www.googleapis.com/auth/spreadsheets ;;
    *) die "no such service as $w (gmail, drive, docs, slides, calendar, sheets)" ;;
  esac
  case " $scopes " in *" $s "*) ;; *) scopes="$scopes $s" ;; esac
done
[ -n "$scopes" ] || die "names no service: give gmail, drive, docs, slides, calendar or sheets"
asked="${scopes# } openid https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile"

cfg=$HOME/.config/gws
stage=$HOME/.config/gws-accounts/.signin.$$
cleanup() { [ -n "$stage" ] && rm -rf "$stage"; }
trap cleanup EXIT
trap 'exit 1' INT TERM HUP
mkdir -p "$stage" || die "cannot make the staging directory"

# The client: the one the yard already holds, else asked for. Each prompt has no
# newline, and each answer is followed by one, since a pipe echoes nothing: the
# leader hands over a prompt once a line.
cid=; csec=
if [ -f "$cfg/client_secret.json" ]; then
  held=$(cat "$cfg/client_secret.json"); cid=$(first "$held" client_id); csec=$(first "$held" client_secret)
fi
if [ -z "$cid" ] || [ -z "$csec" ]; then
  printf 'Paste the OAuth client ID:'; read -r cid || die "stdin closed before the client ID was given"; echo
  printf 'Paste the OAuth client secret:'; read -r csec || die "stdin closed before the client secret was given"; echo
fi
case $cid in ''|*[!A-Za-z0-9._-]*) die "that is no client ID" ;; esac
case $csec in ''|*[!A-Za-z0-9._-]*) die "that is no client secret" ;; esac
# gws's own shape, so that a person with a terminal can run gws here later.
printf '{\n  "installed": {\n    "client_id": "%s",\n    "client_secret": "%s",\n    "project_id": "",\n    "auth_uri": "https://accounts.google.com/o/oauth2/auth",\n    "token_uri": "https://oauth2.googleapis.com/token",\n    "auth_provider_x509_cert_url": "https://www.googleapis.com/oauth2/v1/certs",\n    "redirect_uris": ["http://localhost"]\n  }\n}\n' "$cid" "$csec" >"$stage/client_secret.json"

# Nothing listens on the redirect: the person's browser cannot open it, and
# that is how the address stays in its address bar to be copied.
verifier=$(head -c 48 /dev/urandom | b64url)
challenge=$(printf '%s' "$verifier" | openssl dgst -sha256 -binary | b64url)
state=$(head -c 18 /dev/urandom | b64url)
n=$(od -An -N2 -tu2 /dev/urandom | tr -d ' ')
[ "${#verifier}" -eq 64 ] && [ "${#challenge}" -eq 43 ] && [ "${#state}" -eq 24 ] && [ -n "$n" ] || die "could not make random values"
port=$((49152 + n % 16384))
redirect=http://127.0.0.1:$port
hint=; [ -n "$expect" ] && hint="&login_hint=$(enc "$expect")"
printf '%s\n' "https://accounts.google.com/o/oauth2/v2/auth?client_id=$cid&redirect_uri=$(enc "$redirect")&response_type=code&scope=$(enc "$asked")&state=$state&code_challenge=$challenge&code_challenge_method=S256&access_type=offline&prompt=select_account%20consent$hint"

tries=0
while [ $tries -lt 4 ]; do
  tries=$((tries+1))
  printf 'Paste the address your browser could not open:'
  read -r pasted || die "stdin closed before an address was pasted"; echo
  pasted=$(printf '%s' "$pasted" | tr -d '[:space:]')
  code=; st=; err=; form=
  case $pasted in
    4/*|4%2F*) form=code; code=$pasted ;;
    "$redirect"/\?*|"$redirect"\?*|"${redirect#http://}"/\?*)
      form=address; q=${pasted#*\?}; q=${q%%#*}
      oifs=$IFS; IFS='&'; set -f
      for kv in $q; do case $kv in code=*) code=${kv#code=} ;; state=*) st=${kv#state=} ;; error=*) err=${kv#error=} ;; esac; done
      IFS=$oifs; set +f ;;
    http*://*|127.0.0.1*|localhost*) echo "google-login: that address is not this sign-in's: it should start $redirect/" >&2; continue ;;
    *) echo "google-login: that is no address or code" >&2; continue ;;
  esac
  if [ "$form" = address ]; then
    case $pasted in *"#"*) frag=", and a fragment after a #" ;; *) frag= ;; esac
    proof "the address held, in order: $(printf '%s' "$q" | tr '&' ' ' | sed 's/=[^ ]*//g')$frag"
  fi
  if [ -n "$err" ]; then
    case $err in *[!A-Za-z0-9_.-]*) err=an_error ;; esac
    echo "google-login: Google said $err (did you decline?): open the page again and approve" >&2; continue
  fi
  # The state binds an address to this page. A code pasted alone has none; it is
  # bound by the verifier, which Google checks against the challenge.
  if [ "$form" = address ] && [ "$st" != "$state" ]; then
    echo "google-login: that address is from another page than this sign-in's: open this page again" >&2; continue
  fi
  [ "$form" != address ] || proof "the address's state is this page's state"
  case $code in ''|*[!A-Za-z0-9%._~/-]*) echo "google-login: the address holds no code" >&2; continue ;; esac
  # The proof's thief (see the header): the first exchange of the run, when asked,
  # carries a verifier that is not this page's.
  sent=$verifier
  if [ -n "${GOOGLE_LOGIN_PROOF_THIEF:-}" ]; then
    sent=$(head -c 48 /dev/urandom | b64url); GOOGLE_LOGIN_PROOF_THIEF=
    proof "this exchange sends a verifier that is not the page's, as a thief's would"
  fi
  out=$(printf 'grant_type=authorization_code&code=%s&client_id=%s&client_secret=%s&redirect_uri=%s&code_verifier=%s' \
    "$(printf '%s' "$code" | sed 's|/|%2F|g')" "$cid" "$csec" "$(enc "$redirect")" "$sent" |
    curl -s --max-time 20 -w '\n%{http_code}' -d @- "$endpoint") || die "could not reach $endpoint (curl exit $?)"
  http=$(printf '%s' "$out" | tail -n 1); body=$(printf '%s' "$out" | sed '$d')
  if [ "$http" != 200 ]; then
    why=$(first "$body" error); case $why in ''|*[!a-z_]*) why="status $http" ;; esac
    proof "Google answered $http: error=$(first "$body" error | words) error_description=$(first "$body" error_description | words)"
    echo "google-login: Google refused the code ($why): it was used already, or it is not this page's: open the page again" >&2; continue
  fi
  rt=$(first "$body" refresh_token); got=$(first "$body" scope)
  proof "Google answered 200, and its answer holds: $(printf '%s' "$body" | grep -o '"[A-Za-z_]*"[[:space:]]*:' | tr -d ' ":' | sort -u | tr '\n' ' ')"
  rte=$(num "$body" refresh_token_expires_in)
  proof "refresh_token ${#rt} characters, expires_in $(num "$body" expires_in), token_type $(first "$body" token_type | words), refresh_token_expires_in ${rte:-none}"
  proof "scope granted: $(printf '%s' "$got" | words)"
  [ -n "$rt" ] || die "Google gave no refresh token"
  case $rt in *[!A-Za-z0-9._~/-]*) die "what Google answered is no refresh token" ;; esac
  # Granular consent: a person may untick a scope, and the login would then lack it.
  for s in $asked; do case " $got " in *" $s "*) ;; *) die "you did not grant $s: nothing was kept" ;; esac; done
  printf '{\n  "type": "authorized_user",\n  "client_id": "%s",\n  "client_secret": "%s",\n  "refresh_token": "%s"\n}\n' "$cid" "$csec" "$rt" >"$stage/credentials.json"

  # gws reads what was written, and names whose it is.
  status=$(GOOGLE_WORKSPACE_CLI_CONFIG_DIR=$stage "$gws" auth status 2>/dev/null)
  user=$(first "$status" user)
  proof "gws auth status says: storage $(first "$status" storage | words), user $user, token_valid $(flag "$status" token_valid), has_refresh_token $(flag "$status" has_refresh_token), token_error $(first "$status" token_error | words)"
  [ "$(first "$status" storage)" = plaintext ] || die "gws does not read the login that was written"
  [ -n "$user" ] || die "gws reads the login and names no account ($(first "$status" token_error))"
  case $user in */*|.|..) die "gws names no account an address can be" ;; esac
  if [ -n "$expect" ] && [ "$user" != "$expect" ]; then die "you signed in as $user, and this sign-in is for $expect: nothing was kept"; fi

  # Where it lives (3.5). A login that gws's own sign-in made as credentials.enc
  # is read before credentials.json, so replacing a login removes that file.
  dest=$cfg
  if [ ! -f "$cfg/credentials.enc" ] && [ ! -f "$cfg/credentials.json" ]; then
    mkdir -p "$cfg" && mv "$stage/credentials.json" "$stage/client_secret.json" "$cfg/" || die "could not keep the login"
  elif [ "$(first "$("$gws" auth status 2>/dev/null)" user)" = "$user" ]; then
    rm -f "$cfg/credentials.enc" "$cfg/token_cache.json"
    mv "$stage/credentials.json" "$stage/client_secret.json" "$cfg/" || die "could not keep the login"
  else
    dest=$HOME/.config/gws-accounts/$user; rm -rf "$dest"; mv "$stage" "$dest" || die "could not keep the login"; stage=
  fi
  echo "signed in: $user ($dest)"
  exit 0
done
die "no usable address was pasted"
