The probe kit of design yardr-vdxa, section 2.3 (findings 1 to 9 and 11 to 14;
finding 10 is also read from gws's source, as the document says), and the
runbook of its proof by hand, whose run against Google is finding 15.

The probes run a real gws against a stand-in for Google, inside a throwaway
container made from the hosted yard's image. They touch no real Google account,
and nothing outside the container. PROOF.md is the one part that is meant for a
real account, and a person runs it.

Files

  standin-google.js   stands in for oauth2.googleapis.com (a token exchange and a
                      refresh) and www.googleapis.com (userinfo). The account it
                      answers for is the one in /tmp/who (ada@example.com when
                      none). While /tmp/revoked exists, a refresh answers
                      invalid_grant for the accounts it lists (all of them when it
                      is empty). While /tmp/challenge exists it does what Google
                      does for a code issued with a PKCE challenge: a code is
                      exchanged only with a code_verifier whose S256 is that
                      challenge, only once, and only with the redirect address in
                      /tmp/redirect, and the answer's scope is the one in
                      /tmp/scopes. probe-pkce.sh writes those three files from the
                      page the login program printed. The wording of its errors is
                      the kit's own, not seen from Google.
  standin-setup.sh    as root: a certificate authority only this container
                      trusts, the two Google names pointed at 127.0.0.1, and the
                      stand-in started there.
  probe.sh            as the yard user: 2.3.1 to 2.3.9. It installs gws 0.22.5
                      under ~/.local the way the yard user must, and in 2.3.9 it
                      drives google-login-replay.sh.
  probe-pkce.sh       as the yard user, with gws installed under ~/.local:
                      2.3.10 to 2.3.13. It drives google-login.sh as the leader
                      would, plays Google's authorization step, and runs the real
                      google-mint, unchanged and with google-mint-plain.diff.
  probe-scopes.sh     2.3.2, one service at a time: the scopes gws asks for each service
                      word, which google-login.sh's table repeats. It sends nothing to Google
                      and runs wherever gws is installed: `sh probe-scopes.sh <empty dir>`.
  google-login.sh     the sketch of the login command a Google connector would
                      bring (3.2 and 3.5): the program is the OAuth client, with a
                      state and a PKCE challenge, and gws only reads what it wrote.
                      It has two switches for the proof by hand and the build has
                      neither: GOOGLE_LOGIN_PROOF prints what Google answered that
                      is no secret, and GOOGLE_LOGIN_PROOF_THIEF sends one wrong
                      verifier first.
  PROOF.md            the runbook of bead 0: one sign-in by a person against the
                      real Google, under a scratch home, with what to see at each
                      step, which output proves what, and what to do after. It
                      starts with a short road that reuses the client gws already
                      holds, and records the runs of 9 December 2026.
  rehearse.js         the commands of PROOF.md run against a stand-in for Google on
                      loopback, a stand-in gws and a curl that refuses every address
                      but 127.0.0.1, and a run with no curl on PATH: `node rehearse.js`. It needs node, sh, curl
                      and openssl and no container, runs on macOS and Linux, and
                      sends nothing to Google.
  google-login-replay.sh
                      the first sketch, which replayed the pasted address to gws's
                      own listener (2.3.9). It is dropped (3.2) and kept because
                      2.3.9 ran it.
  google-mint-plain.diff
                      the change to google-mint that reads a plain login (3.6,
                      2.3.13), as a diff against the repository's mint. It was made again against main's
                      mint after yardr-gph3 landed, and probe-pkce.sh applies it with git apply.

Running it

  IMAGE=<the hosted yard's image>
  docker run -d --name vdxa-probe --entrypoint sleep "$IMAGE" 3000
  docker exec -u root vdxa-probe mkdir /tmp/kit
  docker cp . vdxa-probe:/tmp/kit
  docker cp ../../../packs/google-mail/google-mint vdxa-probe:/tmp/kit/google-mint
  docker exec -u root vdxa-probe sh /tmp/kit/standin-setup.sh
  docker exec vdxa-probe sh /tmp/kit/probe.sh
  docker exec vdxa-probe sh /tmp/kit/probe-pkce.sh
  docker rm -f vdxa-probe

Run `docker cp` from this directory. It copies the repository's own google-mint,
so the probes read the mint as it stands. Each run takes a few minutes, most of it
waiting on gws. The container needs the network once, for npm. The stand-in takes
each code once while a challenge is set, so a second run of probe-pkce.sh needs a
fresh container, or the stand-in started again.

What it cannot show

What only a real Google account answers. PROOF.md, the runbook of bead 0, is the
proof by hand, and it ran on 9 December 2026 (finding 15 of the document): Google
took the challenge, the state and a redirect that nothing serves, enforced the
verifier, and answered with a refresh token and the scopes. What the probes and
that run still leave is the document's "Not tried" list: granular consent, the
lapse after the access is removed, a phone's browser, a hosted box, and the
screens of a client made for this.

One finding the kit does not repeat: the document's 2.3.3 quotes what real Google
answered a made-up client (`invalid_client`). That run came before the stand-in
took the two Google names over, and the stand-in answers every code.
