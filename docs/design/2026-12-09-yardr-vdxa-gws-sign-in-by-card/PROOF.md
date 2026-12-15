# Proof by hand: does Google take the pasted address?

Design yardr-vdxa, bead 0. For a person at a terminal on a machine with a browser.

The proof ran on 9 December 2026 and passed: Google took the paste (see "What the first runs showed"). This page stays as the runbook for running it again, for instance when a sign-in on a hosted yard starts to fail at Google's page. If the short road then fails in the same way, Google has ended the redirect, and the design's question 8 is the one to ask.

There are two roads.

- **The short road** reuses the Google client that gws already holds on your machine. It is three commands, one link and one paste, and takes about 5 minutes. You make nothing in Google's console, and the program asks you for no client ID and no secret.
- **The long road** makes a client of your own in Google's console, once. It takes about 20 minutes, 10 of them in the console. Take it where gws holds no client, or to see what Google shows for a client made for this.

## The short road

You need gws installed and signed in once on your machine, so that it holds a client file at `~/.config/gws/client_secret.json` (if you set `GOOGLE_WORKSPACE_CLI_CONFIG_DIR`, the file is in that directory, and the first command should copy it from there). The file should start `{"installed":`, which is a Desktop app client. A client of another type cannot take this redirect. You also need a browser you can copy an address from, and `sh`, `curl` and `openssl`, which macOS and Linux have. With no client file, take the long road.

Run the commands from this folder, the one that holds `google-login.sh`, in one terminal window. Your own gws login is neither read nor changed. The program runs with a scratch home of its own, and the one file of yours that it reads is the copy of `client_secret.json` that the first command makes.

**First command: make a scratch home with the client in it.**

```sh
P=$(mktemp -d) && mkdir -p "$P/home/.config/gws" && install -m 600 ~/.config/gws/client_secret.json "$P/home/.config/gws/client_secret.json" && echo "$P"
```

You should see a path under your temporary directory and no error. `P` lives in this terminal window, so use the same window for the next two commands. In a new one, set `P` to that path again. If `install` says `No such file or directory`, gws holds no client here: run the third command to remove what this one made, and take the long road.

**Second command: sign in.**

```sh
env -i HOME="$P/home" PATH="$PATH" GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=file GOOGLE_LOGIN_PROOF=1 sh ./google-login.sh gmail drive
```

It asks you for nothing. It prints one very long line, which is the link, and waits at this prompt. Leave it waiting:

```text
Paste the address your browser could not open:
```

*The link.* In the browser:

1. Select the long line (triple-click it), copy it and open it.
2. Choose the Google account to sign in as.
3. If Google has not verified the client's app, it stops you with a warning that says "Google hasn't verified this app". Every person who signs in through an unverified app of their own sees it, so expect it. Choose the link "Go to <the app's name> (unsafe)", and not the button "Back to safety". If no warning comes, go on to the next step.
4. Google lists what the app may do. Leave every box ticked and approve.
5. Your browser is sent to an address that starts `http://127.0.0.1:` and fails to open it ("This site can't be reached", or whatever your browser says). That is expected: nothing listens there.
6. Click in the address bar so that it shows the whole address, select all of it and copy it.

*The paste.* Go back to the terminal, paste the address after the prompt and press Enter. Do it soon after you copied it, since Google's pages do not say how long a code lasts. You should see these lines, with your own address and Google's own values:

```text
proof: the address held, in order: state iss code scope authuser hd prompt
proof: the address's state is this page's state
proof: Google answered 200, and its answer holds: access_token expires_in id_token refresh_token scope token_type
proof: refresh_token 127 characters, expires_in 3599, token_type Bearer, refresh_token_expires_in none
proof: scope granted: https://www.googleapis.com/auth/gmail.modify openid https://www.googleapis.com/auth/userinfo.profile https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/drive
proof: gws auth status says: storage plaintext, user <your address>, token_valid true, has_refresh_token true, token_error
signed in: <your address> (<the scratch directory>/home/.config/gws)
```

The `proof:` lines hold no secret. They name the fields of Google's answer and give lengths, and they never print the code, the verifier, the client's secret or the refresh token. Google's names and numbers may differ a little from these, which came from a Google Workspace account. If the run ends on another line, "Which output proves what" says what it means.

The `signed in:` line is the pass. Google took the page, the browser kept the address, and the code exchanged for a refresh token.

**To see Google refuse a thief too (optional, 3 more minutes).** Run the second command again with one more variable, which makes the program send one wrong verifier with the first address you paste:

```sh
env -i HOME="$P/home" PATH="$PATH" GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=file GOOGLE_LOGIN_PROOF=1 GOOGLE_LOGIN_PROOF_THIEF=1 sh ./google-login.sh gmail drive
```

Open the new link, approve and paste the new address, as before. You should see:

```text
proof: the address held, in order: state iss code scope authuser hd prompt
proof: the address's state is this page's state
proof: this exchange sends a verifier that is not the page's, as a thief's would
proof: Google answered 400: error=invalid_grant error_description=Invalid code verifier.
google-login: Google refused the code (invalid_grant): it was used already, or it is not this page's: open the page again
Paste the address your browser could not open:
```

That refusal is the pass. Stop the program with Ctrl-C, which removes its staging directory. If the run ends `signed in:` instead, Google accepted a verifier that does not match the page's challenge, and the second outcome applies. On 9 December the same code, pasted next with the right verifier, was refused too, so there is no need to try that again (step 7 of the long road says why).

**Third command: clean up.**

```sh
rm -rf -- "${P:?}"
```

You should see nothing. That removes the scratch home, with the copy of the client and the new login in it.

**Skip step 9 of the long road on this road.** The client is the one your own gws uses. Removing the app's access in Google's account page would very likely end gws's login on your machine as well, since both belong to that client. I did not check. The grant stays listed there under the app's name. The refresh token that was in the deleted directory stays valid at Google until Google ends it by its own rules, such as six months unused, and nothing on your machine holds it.

Then write down what you saw ("What to write down") and say "the paste works" or "Google refuses it" on the bead ("The two outcomes"). To see what the program prints before you spend a sign-in, `node rehearse.js` plays the whole thing against a stand-in on your own machine (step 2 of the long road).

## What this settles

Before the first run, every probe had run against a stand-in for Google, and three rounds of critique could only argue about what Google does. This is the run against the real thing. The design rests on four answers that only Google can give, and all four held on 9 December 2026:

1. Google takes the sign-in page the program prints. The page carries a PKCE challenge (S256), a state, the scopes, and a redirect to `http://127.0.0.1:<port>`, which nothing serves.
2. The browser, left on that address, still shows it, so a person can copy it.
3. Google answers the exchange of the pasted code with a refresh token and the scopes that were granted.
4. Google refuses an exchange whose verifier is not the one the page's challenge came from.

If one had not held, the design would have taken its fallback ("The two outcomes", at the end).

## What the first runs showed (9 December 2026)

Run 1 and run 2 were made on a Mac, with gws 0.22.5 and this kit's `google-login.sh` as it stood before the curl check was added, in the way that this page now calls the short road. The yardmaster drove the terminal, and mckean did the browser step and sent the address back. The client was the Desktop one that gws already held on that machine, copied into a scratch home, so the program asked for none. It was not made for this proof, so the console steps (step 3 of the long road) were not run. The account was a Google Workspace one.

**Run 1, the whole address: it passed.** The program printed the lines of the short road above, ending on its `signed in:` line. Google took the S256 challenge, the state and a redirect to `127.0.0.1:<port>` that nothing served. The browser kept the address and it was copied. The exchange answered 200 with a refresh token and the granted scopes, and gws read the plain login the program wrote and named the account. So answers 1 to 3 hold.

**Run 2, a wrong verifier: it passed.** With `GOOGLE_LOGIN_PROOF_THIEF=1` the first exchange carried a verifier that was not the page's:

```text
proof: the address held, in order: state iss code scope authuser hd prompt
proof: the address's state is this page's state
proof: this exchange sends a verifier that is not the page's, as a thief's would
proof: Google answered 400: error=invalid_grant error_description=Invalid code verifier.
```

So answer 4 holds: Google checks the verifier against the page's challenge for this client. The same code, pasted next with the right verifier, was refused too (`proof: Google answered 400: error=invalid_grant error_description=Bad Request.`). **A refused attempt spends the code.** That is the second of the two things step 7 allows, and after any refusal the way on is to approve the page again.

**What differed from the runbook.** The address Google sent the browser to carried `iss` and `hd`, which a Workspace account's address held, and its `scope` listed `email profile` as well as the full scopes. The program reads each name by itself, so none of this changed what it does. The answer carried no `refresh_token_expires_in`, so it says nothing of when the token ends.

**Cleaned up.** The program and its feeders were stopped, and the scratch directory, with the refresh token in it, was removed. The machine's own gws login was not touched: its file kept its date, and `gws auth status` still said `token_valid: true`. The grant stays listed at Google under the gws app.

**Run 1 again, with a client made for yardr: it passed.** Later that day the first run was repeated with the Desktop client that mckean had made for yardr, in a project of his own. It is an External app that Google has not verified. The account was one of his choosing, and the scopes were Gmail's and Drive's. Google showed its warning (below), and then the consent. The program's lines were those of run 1. The address held `state iss code scope authuser hd prompt` and its state was the page's. The exchange answered 200 with `access_token`, `expires_in` (3599), `id_token`, `refresh_token` (127 characters), `scope` and `token_type` (Bearer), and no `refresh_token_expires_in`. The scopes granted were `userinfo.email`, `userinfo.profile`, `openid`, `drive` and `gmail.modify`, in another order than the first client's, which the program does not depend on. `gws auth status` said `token_valid` and `has_refresh_token` were true, with no `token_error`. So the paste works with a client of the person's own as well. The scratch home with the token was deleted, and mckean's own gws logins were untouched.

**The warning screen.** Every person who signs in through an unverified app of their own sees it, so the short road and the cards say to expect it. Its words are from a screenshot of the rerun, with the developer's address left out:

> **Google hasn't verified this app**
>
> The app is requesting access to some sensitive info in your Google Account. Until the developer (<the developer's address>) verifies this app with Google, you shouldn't use it.
>
> Continue only if you understand the risks and trust the developer (<the developer's address>).
>
> Go to yardr (unsafe) · Back to safety

yardr was the name that app was given. The link that continues is "Go to <the app's name> (unsafe)". It is the screen of an External app that Google has not verified. No warning was mentioned for the first client.

**Not tried:**

- Run 3, a box left unticked on Google's screen.
- Step 9, removing the access and looking at the lapsed login. It was not done: the first runs skipped it, since the client was the machine's own gws client, and the rerun did not do it either.
- A fresh code alone: after the refused attempt, approving the page again and pasting only the new code. It needs a third sign-in.
- A phone's browser, and a hosted box.
- The consent screens in full. For the first client nobody wrote down the audience, the publishing status or the words of Google's screens, and it belonged to a project other than the person's own, so its screen was likely an External one. For the second client, an External app that Google has not verified, the warning's words are below, and its publishing status and the words of its consent screen's own list were not written down.
- The console steps that make a client (step 3 of the long road). Both clients were made before the runbook was.

## What it touches

- A scratch directory, and nothing else on your machine. The program runs with `HOME` set inside it, so your own gws login (`~/.config/gws` and `~/.config/gws-accounts`) and your client file are neither read nor replaced. I checked that on a Mac with the network switched off. gws read a made-up plain login from a scratch home, looked for its configuration under that home when `HOME` was all that was set, wrote no file, and left the files of the real directory as they were. On the short road the one file of yours that is read is `client_secret.json`, to copy it, and nothing there is changed.
- Your shell variables. `env -i` hands the program only the variables on its line and drops the rest, so a `GOOGLE_WORKSPACE_CLI_*` or `GWS_BIN` of yours cannot reach it. `GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=file` keeps gws's key in a file of the scratch directory instead of the Keychain.
- Google, as you. The program sends the code, the verifier and your client's ID and secret to Google's token endpoint, and gws's `auth status` asks Google for a token and the account's name. Nothing else leaves the machine.
- What stays at Google: your grant. On the long road step 9 removes it, and on the short road nothing does (see the third command). The OAuth client stays in your project until you delete it.

## The long road: a client of your own

Take this road where gws holds no client file, or to see what Google shows for a client made for this, which bead 7 also needs. It makes a client in Google's console once (step 3). The steps keep the numbers that the design cites.

### What you need

- A terminal on macOS or Linux, and a browser you can copy an address from.
- `sh`, `curl` and `openssl`, which both systems have, and `node`, for the optional rehearsal of step 2 alone.
- `gws` on your PATH. Install it as step 1 of [docs/google.md](../../google.md) says. The probes ran 0.22.5.
- A Google account, and a Google Cloud project you may add an OAuth client to.
- This folder. Every command below runs from it.

### 1. Check the tools

```sh
command -v sh curl openssl gws
```

You should see four paths, one per line. A tool that is missing prints nothing: install it first. The program itself names a missing curl, openssl or gws in one line before it asks for anything.

### 2. Rehearse it (optional, a minute)

```sh
node rehearse.js
```

You should see run 1, run 2 twice (once with a stand-in that keeps a code through a refused attempt, once with one that spends it), run 3, and a run with no curl on PATH. Each run shows the lines the program prints, with `<you paste …>` where you will type, then lines that start `ok`. The last line reads `rehearse: every check passed, and nothing was sent to Google`. A line that starts `FAIL` says what broke, usually a missing tool.

The rehearsal sends nothing to Google. The program talks to a stand-in on your own machine, `gws` is a stand-in too, and the `curl` it uses refuses every address but `127.0.0.1`. Read the transcript once. The real run prints the same lines with your values, and Google's own where they differ (`iss`, `hd`, the order of the scopes).

### 3. Make the client in Google's console (once)

These steps follow Google's pages on the consent screen and on credentials, read 9 December 2026. The console's labels move, so match them by meaning. No run has followed them yet.

1. In the Google Cloud console, choose a project or make one.
2. Open Menu, then Google Auth platform. If it says it is not configured, click Get Started.
3. Enter an app name, which is the name Google's linked-apps page shows in step 9, your address as the support email and your address as the contact email. Under Audience choose Internal if your Google account belongs to a Google Workspace organization, otherwise External. Agree to the policy and click Create.
4. If you chose External, open Audience and add your own address under Test users.
5. Open Menu, Google Auth platform, Clients. Click Create Client, choose the application type Desktop app, give it a name and click Create.
6. Copy the client ID and the client secret. Google's page does not say whether the console shows the secret again later, so keep the window open until run 1 has used both.

The proof calls neither Gmail nor Drive, so no API needs enabling. If Google's page or gws names one anyway, that is an answer: write it down.

Write down the audience you chose and the publishing status the console shows for the app (Testing or In production).

### 4. Make the scratch directory

```sh
P=$(mktemp -d) && mkdir "$P/home" && echo "$P"
```

You should see a path under your temporary directory. `P` lives in this terminal window. Use the same window for every step below. In a new one, set `P` to that path again.

### 5. Run 1: sign in, and paste the address

```sh
env -i HOME="$P/home" PATH="$PATH" GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=file GOOGLE_LOGIN_PROOF=1 sh ./google-login.sh gmail drive
```

The two services, `gmail drive`, are the ones whose scopes Google treats as restricted, as I know its categories, so they are the strictest test of its consent rules. They are also two services in one login, which is the union the design builds on. The program asks for the client first:

```text
Paste the OAuth client ID:
```

Paste the ID and press Enter. A blank line follows, then the same for the secret:

```text
Paste the OAuth client secret:
```

You typed both at the program's own prompts, so the shell never saw them and they are not in your shell history. The terminal shows them and keeps them in its scrollback until step 10. Do not put them on the command line or in a variable before the command. That is the one way to land them in history.

Then the program prints the page's address, about 600 characters on one line, and waits at the next prompt:

```text
https://accounts.google.com/o/oauth2/v2/auth?client_id=…&redirect_uri=http%3A%2F%2F127.0.0.1%3A<port>&response_type=code&scope=…&state=…&code_challenge=…&code_challenge_method=S256&access_type=offline&prompt=select_account%20consent
Paste the address your browser could not open:
```

Leave the terminal waiting here. Ctrl-C stops it, and the program removes its staging directory on the way out. Go to the browser:

1. Triple-click the long line to select all of it, copy it, and open it in your browser.
2. Choose the Google account you are signing in as.
3. Google puts a warning in front of an app it has not verified, and every person who signs in through an unverified app of their own sees it. On 9 December it said "Google hasn't verified this app", and the link that continues was "Go to <the app's name> (unsafe)", beside a button "Back to safety". Note the words you see, and continue by that link.
4. Google lists what the app may do. Note the list, and leave every box ticked.
5. Approve. Your browser is sent to `http://127.0.0.1:<port>/?…` and fails to open it, with "This site can't be reached" or whatever your browser says. That is expected, since nothing listens there.
6. Click in the address bar so that it shows the whole address, select all of it, and copy it.

The address should start `http://127.0.0.1:` and the port from the page, then `/?`, then names that include `state=` and `code=`. They come after the `?`, not after a `#`. If the bar is empty or shows another page, the browser did not keep the address. Note which browser, and try another.

Back in the terminal, paste the address and press Enter. Do it soon after you copy it. Google's pages do not say how long a code lasts, and a refusal of an old one is an answer to write down. You should see the lines of the short road, with your own values and Google's own lists. If the run ends on another line, "Which output proves what" says what it means.

### 6. Look at what was kept

```sh
ls -l "$P/home/.config/gws"
```

You should see two files, `client_secret.json` and `credentials.json`, both `-rw-------`.

```sh
env -i HOME="$P/home" PATH="$PATH" GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=file gws auth status
```

You should see JSON with `"storage": "plaintext"`, `"keyring_backend": "file"`, `"user"` set to your address, `"token_valid": true` and `"has_refresh_token": true`. gws used the refresh token the program wrote to get a fresh access token from Google, which is a second check that the token works. The output names your account, so keep it out of anything public.

### 7. Run 2: a wrong verifier

A thief who saw the code, and who holds the client's ID and secret, still lacks the verifier. Google calls a Desktop client's secret no secret, so that is the case to rule out. This run plays the thief once. With `GOOGLE_LOGIN_PROOF_THIEF=1` the program sends a verifier that is not the page's with the first code you paste.

```sh
env -i HOME="$P/home" PATH="$PATH" GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=file GOOGLE_LOGIN_PROOF=1 GOOGLE_LOGIN_PROOF_THIEF=1 sh ./google-login.sh gmail drive
```

The scratch directory holds the client now, so this run asks for none. You should see a new page address and the paste prompt. Open the address, choose the account, approve, and copy the address from the bar, as in step 5. Paste it. You should see:

```text
proof: the address held, in order: state iss code scope authuser hd prompt
proof: the address's state is this page's state
proof: this exchange sends a verifier that is not the page's, as a thief's would
proof: Google answered 400: error=invalid_grant error_description=Invalid code verifier.
google-login: Google refused the code (invalid_grant): it was used already, or it is not this page's: open the page again
Paste the address your browser could not open:
```

That refusal is the pass. If the run ends `signed in:` here instead, Google accepted a verifier that does not match the page's challenge, and the second outcome applies.

Next paste the code alone. It is the part of the address after `code=` and before the next `&`, and it starts `4/`. On 9 December Google refused it (`proof: Google answered 400`, with `Bad Request`): a refused attempt spends the code. So expect that, and then try the one case that run 2 left open:

- Open the same page again, which is the long address the program printed, approve, copy the new address, and paste its code alone. This time the run should end `signed in:`, and the code alone works. This is the third sign-in the first runs did not make.

Write down what it said.

### 8. Run 3: one box unticked (optional)

Run the command of step 5 again. It holds the client, so it asks for none. On Google's page untick one permission, Gmail's if Google lets you, and paste the address. You should see:

```text
google-login: you did not grant https://www.googleapis.com/auth/gmail.modify: nothing was kept
```

and the login from before is as it was. If Google's page has no box to untick, write that down and go on. This line is from the rehearsal and not from Google, since the first runs did not make this run.

### 9. Remove the access, and look at a lapsed login

**Skip this step if the client is one that your own gws also uses**, as it is on the short road. Removing the app's access would very likely end your gws login too. I did not check.

First remove the grant. Open <https://myaccount.google.com/linkedapps>, choose Access to your Google Account, pick the app by the name you gave it, choose See details, then Remove access, then Confirm. That is Google's page on managing linked apps, read 9 December 2026.

Then ask gws again:

```sh
env -i HOME="$P/home" PATH="$PATH" GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=file gws auth status
```

You should see `"token_valid": false`, a `"token_error"` in Google's own words, and no `"user"`. Those words are what the mint prints after "has lapsed". If it still says `"token_valid": true`, removing access did not revoke the token yet. Google's page does not say whether it does. Wait a few minutes, run it again, and write down what you saw.

### 10. Clean up

```sh
rm -rf -- "${P:?}"
```

You should see nothing. That removes the scratch directory and the login with it. Your terminal still shows the client secret in its scrollback: clear it (Command-K in Terminal) or close the window. If you will not use the client again, delete it under Menu, Google Auth platform, Clients. Keep it if you will run bead 7 with it, and never delete a client that your own gws uses.

## Which output proves what

| You see | It proves | If you do not |
|---|---|---|
| Google's page opens, asks which account, then asks you to approve | Google takes the page: the client ID, the S256 challenge, the state, the scopes, and a redirect to an address that nothing serves | An error page. Read it. One that names the redirect or the loopback address is the second outcome. One that names `code_challenge` is a defect in the page the program makes: write the words down and stop. A warning that says "Google hasn't verified this app" is no failure: continue by its "Go to … (unsafe)" link. "Access blocked" or "not a test user" is the consent screen: add your address as a test user and run again |
| After you approve, the browser fails to open `http://127.0.0.1:<port>/?…` and the address bar still holds it | A redirect that nothing serves leaves an address a person can copy | An empty bar, or another page: name the browser and try a second. If none keeps the address, the second outcome |
| `proof: the address held, in order: state iss code …`, then `the address's state is this page's state` | Google returns the state unchanged, in the query | `google-login: that address is from another page`: look at the address. If `state=` follows a `#`, Google put it in the fragment, which the program does not read. Write that down |
| `proof: Google answered 200`, with `refresh_token` in the list after `holds:` and Gmail's and Drive's scopes in `scope granted:` | The code exchanged against the verifier, and the answer holds a refresh token and the scopes that were granted | `Google gave no refresh token`, or `you did not grant …`: write down the `holds` and `scope granted` lines |
| `signed in: <your address> (…)` | The paste works end to end. The program checked the state, exchanged the code and wrote the login, and gws read it and named you | |
| Step 6 (long road): `"storage": "plaintext"` and `"token_valid": true` | gws reads the plain login, and its refresh token works | `"token_valid": false`: write down `token_error` |
| The wrong-verifier run: `Google answered 400: error=invalid_grant` after `this exchange sends a verifier that is not the page's` | Google holds the page's challenge for this client, so a code seen elsewhere is no use without the verifier | `signed in:` at once: Google accepted a verifier that does not match the page's challenge, which is the second outcome |
| Step 7: a fresh code alone, from the page approved again, ends `signed in:` | The code alone works, and the page can be approved again after a refusal | A refusal that a second approval does not cure: write down the words |
| Step 9 (long road, a client of your own): `"token_valid": false` and a `token_error` | Removing the access revokes the token, and these are Google's real words for a lapse | `true` after several minutes: write that down |

## What to write down

Put these on the bead, in your own words:

1. The audience you chose, and the publishing status the console shows for the app (the long road). On the short road, those of the project that owns the client, if you can find them.
2. The browser, its version, and what it showed for the address that nothing serves.
3. The words of Google's warning for an unverified app, which link continued, and the permissions it listed.
4. The `proof: the address held` line.
5. The `proof: Google answered 200` lines: the names Google's answer holds, the length of the refresh token, `expires_in` and `refresh_token_expires_in`.
6. The wrong-verifier run: the `error_description` Google gave for the wrong verifier, and what happened with the code alone.
7. Run 3, if you did it: whether Google let you untick a box.
8. Step 9, if you did it: the `token_error`, and whether removing the access took effect at once.

Leave off the client secret, any code, the refresh token and every file of the scratch directory.

## What this leaves to bead 7

What the runs of 9 December did not try, to be tried with a client of the person's own, on a hosted yard:

- A phone's browser, where the failed address may not stay in the bar.
- The four cards on a hosted yard, from the web view and from an app, and `install-gws` on the hosted image.
- The mint reading this login, and one read call through it.
- A second account, and a second connector's services in one login.
- Run 3, a box unticked, if Google's screen offers one. Step 9, the lapse after the access is removed, and the words the mint prints then. A fresh code alone after a refused one.
- The consent screen of a client that the person made by the console steps: its audience, its publishing status, and the words of each screen but the warning's.
- Whether the yardmaster's relay is good enough.

## The two outcomes

A defect in the program itself is neither outcome. Google might name a scope in another form than the program asked for it, for instance, and the program would stop on that. Write down the `proof:` lines, and run it again once the sketch is fixed.

**The paste works.** Google's page opened, the browser kept the address, the run ended `signed in:`, and the wrong verifier was refused. Say "the paste works" on the bead, with the answers above. Beads 3 to 6 go as the design says, and bead 7 later tries the same on a phone and on a hosted yard. This is what the runs of 9 December showed, with two clients, and mckean decided to build as designed on that result, accepting that Google's own page calls this redirect unsupported and may end it (design 3.8).

**Google refuses it.** Any one of these: Google's page refuses the redirect, no browser you have keeps the address, Google refuses a fresh code that comes with the right verifier, or Google accepts a verifier that is not the page's. Write down the exact words and stop. Do not retry in a loop. Beads 3 to 6 wait, and the design takes its fallback, which is a redirect that something serves. The person's client becomes a Web application client whose authorized redirect is a page the operator hosts, and that page shows the code for the person to copy. The program changes only in where the redirect points, and the person's console steps change with it. The page is the operator's to host, so it is a question for mckean (the design's question 8) and not a build. A person with a terminal of their own has a cheaper way meanwhile: sign in with gws there and paste `gws auth export` through a secret card. The design left that out for what it costs (its section 4). If Google ends the redirect after beads 3 to 6 are built, this is where the design goes then.
