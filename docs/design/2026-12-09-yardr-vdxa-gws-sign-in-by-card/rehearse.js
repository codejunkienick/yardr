// Design yardr-vdxa, PROOF.md: the commands of the proof by hand, run against a
// stand-in for Google, so that a person can see what they print, and that their
// machine can run them, before one sign-in is spent on the real Google.
//
//   node rehearse.js
//
// Nothing here is sent to Google. The sketch is started under the same env -i
// line as PROOF.md's, with two more variables: GOOGLE_TOKEN_ENDPOINT, which the
// sketch takes for a loopback address alone, and GWS_BIN, which names a
// stand-in gws that answers `auth status` and nothing else. A curl first on PATH
// refuses every address but 127.0.0.1, so a mistake here cannot reach Google
// either. The stand-in enforces PKCE as RFC 7636 says a server must, and its
// words for a refusal are this file's, not Google's. This file plays Google's
// authorization step and the browser: it reads the page the sketch printed and
// answers with the address a browser would have been left on.
const http = require("http");
const crypto = require("crypto");
const fs = require("fs");
const os = require("os");
const path = require("path");
const cp = require("child_process");

const kit = __dirname;
const root = fs.mkdtempSync(path.join(os.tmpdir(), "vdxa-rehearse-"));
// Whatever ends the run, a crash included, the scratch directory goes with it.
process.on("exit", () => fs.rmSync(root, { recursive: true, force: true }));
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => process.exit(1));
const bin = path.join(root, "bin");
fs.mkdirSync(bin);
const realCurl = cp.execSync("command -v curl", { shell: "/bin/sh" }).toString().trim();
fs.writeFileSync(path.join(bin, "curl"), `#!/bin/sh
for a in "$@"; do case $a in http*) case $a in http://127.0.0.1:*) ;; *) echo "rehearse: curl refuses $a: this run is not for Google" >&2; exit 7 ;; esac ;; esac; done
exec ${realCurl} "$@"
`, { mode: 0o755 });
fs.writeFileSync(path.join(bin, "gws"), `#!/bin/sh
[ "$1 $2" = "auth status" ] || { echo "stand-in gws: auth status only" >&2; exit 2; }
f=\${GOOGLE_WORKSPACE_CLI_CONFIG_DIR:-$HOME/.config/gws}/credentials.json
[ -f "$f" ] || { printf '{"auth_method": "none", "storage": "none"}\\n'; exit 0; }
rt=$(grep -o '"refresh_token"[[:space:]]*:[[:space:]]*"[^"]*"' "$f" | sed 's/.*"\\([^"]*\\)"$/\\1/')
user=$(printf '%s' "\${rt#1//standin-}" | sed 's/AT/@/;s/DOT/./g')
printf '{\\n  "auth_method": "oauth2",\\n  "storage": "plaintext",\\n  "plain_credentials": "%s",\\n  "has_refresh_token": true,\\n  "token_valid": true,\\n  "user": "%s"\\n}\\n' "$f" "$user"
`, { mode: 0o755 });

// The stand-in token endpoint. page is what Google holds for the code it issues:
// the challenge, the redirect and the scopes of the page the sketch printed.
let page = null;
let burn = false; // Google may spend a code on a refused attempt; nobody here knows
let rtExpires = false;
const used = new Set();
const exchanges = [];
const enc = (a) => a.replace("@", "AT").replace(/\./g, "DOT");
const server = http.createServer((req, res) => {
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", () => {
    const f = Object.fromEntries(new URLSearchParams(body));
    let why = "";
    if (used.has(f.code)) why = "Bad Request";
    else if (!f.code_verifier) why = "Missing code verifier.";
    else if (crypto.createHash("sha256").update(f.code_verifier).digest("base64url") !== page.challenge) why = "Invalid code verifier.";
    else if (f.redirect_uri !== page.redirect) why = "redirect_uri_mismatch";
    exchanges.push(why ? `refused (${why})` : "accepted, S256(code_verifier) being the page's challenge");
    res.setHeader("content-type", "application/json");
    if (why) {
      if (burn && why !== "Bad Request") used.add(f.code);
      res.statusCode = 400;
      return res.end(JSON.stringify({ error: "invalid_grant", error_description: why }));
    }
    used.add(f.code);
    const out = { access_token: "ya29.standin", expires_in: 3599, refresh_token: "1//standin-" + enc(page.account), scope: page.granted, token_type: "Bearer", id_token: "x.y.z" };
    if (rtExpires) out.refresh_token_expires_in = 604800;
    res.end(JSON.stringify(out));
  });
});

const fails = [];
let codes = 0; // across runs, since the stand-in remembers each code it has taken
const check = (ok, what) => { console.log(`  ${ok ? "ok  " : "FAIL"} ${what}`); if (!ok) fails.push(what); };
const CID = "111111111111-fakefake.apps.googleusercontent.com", CSEC = "GOCSPX-fakefakefake";
// The page's values are long; a reader needs the names, and which are fixed.
const shorten = (s) => s.replace(/https:\/\/accounts\.google\.com\/\S+/g, (u) => u.replace(/\b(client_id|redirect_uri|scope|state|code_challenge|login_hint)=[^&\s]*/g, "$1=…"));

// run starts the sketch as PROOF.md does and plays the person and the browser.
// pastes are the answers to the address prompt, in order, each given the code
// the browser holds and a function that has the browser approve the page again,
// which issues a new code. The client's two prompts are answered when they come.
function run(title, home, env, pastes, opts) {
  console.log(`\n== ${title}`);
  return new Promise((resolve) => {
    const args = ["-i", `HOME=${home}`, `PATH=${bin}:/usr/bin:/bin`, "GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=file", `GWS_BIN=${bin}/gws`, `GOOGLE_TOKEN_ENDPOINT=http://127.0.0.1:${server.address().port}`, ...env, "sh", path.join(kit, "google-login.sh"), "gmail", "drive"];
    const p = cp.spawn("env", args, { stdio: ["pipe", "pipe", "pipe"] });
    const log = []; // everything in the order a terminal would show it
    let out = "", err = "", seen = 0, n = 0, current = null;
    const type = (shown, real) => { log.push(shown + "\n"); p.stdin.write(real + "\n"); };
    const fresh = () => (current = "4/0Astandin" + ++codes);
    const feed = () => {
      const prompts = [...out.matchAll(/Paste [a-zA-Z ]*:/g)];
      while (seen < prompts.length) {
        const m = prompts[seen++][0];
        if (m.includes("client ID")) type("<you paste the client ID>", CID);
        else if (m.includes("client secret")) type("<you paste the client secret>", CSEC);
        else {
          const next = pastes[n++];
          if (!next) { log.push("<the rehearsal has no answer left for this prompt, so stdin closes>\n"); p.stdin.end(); return; }
          const answer = next(current, fresh);
          type(answer.startsWith("http") ? "<you paste the address from your browser>" : "<you paste the code alone>", answer);
        }
      }
    };
    p.stdout.on("data", (d) => {
      out += d; log.push(d.toString());
      const m = out.match(/^(https:\/\/accounts\.google\.com\/\S+)$/m);
      if (m && !page) {
        const q = new URL(m[1]).searchParams;
        page = { challenge: q.get("code_challenge"), redirect: q.get("redirect_uri"), granted: opts.granted ? opts.granted(q.get("scope")) : q.get("scope"), account: opts.account, state: q.get("state") };
        fresh();
      }
      feed();
    });
    p.stderr.on("data", (d) => { err += d; log.push(d.toString()); });
    p.on("close", (code) => {
      let bol = true;
      for (const ch of shorten(log.join(""))) { if (bol) process.stdout.write("  | "); process.stdout.write(ch); bol = ch === "\n"; }
      if (!bol) process.stdout.write("\n");
      console.log(`  (exit ${code})`);
      page = null;
      resolve({ code, out, err });
    });
  });
}
// address is what the browser's address bar holds after Google's redirect.
const address = (c) => `${page.redirect}/?state=${page.state}&code=${c}&scope=email%20profile%20openid&authuser=0&prompt=consent`;
const mode = (f) => (fs.statSync(f).mode & 0o777).toString(8);
const ls = (d) => (fs.existsSync(d) ? fs.readdirSync(d).sort().join(" ") : "(none)");

server.listen(0, "127.0.0.1", async () => {
  try {
    const home = path.join(root, "home");
    fs.mkdirSync(home);
    const cfg = path.join(home, ".config", "gws");
    const ada = { account: "ada@example.com" };

    // Run 1: the whole address.
    let r = await run("run 1: the whole address", home, ["GOOGLE_LOGIN_PROOF=1"], [(c) => address(c)], ada);
    check(r.code === 0 && /^signed in: ada@example.com /m.test(r.out), "run 1 ends with a signed in line, exit 0");
    check(exchanges.length === 1 && exchanges[0].startsWith("accepted"), "the stand-in saw one exchange: " + exchanges.join("; "));
    const files = ["credentials.json", "client_secret.json"].map((f) => path.join(cfg, f));
    check(files.every((f) => fs.existsSync(f) && mode(f) === "600"), "the login is two files, mode 600, in ~/.config/gws: " + ls(cfg));
    check(!/\.signin/.test(ls(path.join(home, ".config", "gws-accounts"))), "no staging directory is left");

    // Run 2: a wrong verifier first, then the code alone. The client is held now.
    for (const spent of [false, true]) {
      burn = spent; rtExpires = spent; exchanges.length = 0;
      const pastes = [(c) => address(c), (c) => c];
      if (spent) pastes.push((c, again) => again());
      r = await run(`run 2: a wrong verifier first, then the code alone (the stand-in ${spent ? "spends a code on a refused attempt" : "keeps a code through a refused attempt"})`, home, ["GOOGLE_LOGIN_PROOF=1", "GOOGLE_LOGIN_PROOF_THIEF=1"], pastes, ada);
      check(r.code === 0 && /^signed in: /m.test(r.out), "run 2 ends with a signed in line, exit 0");
      check(exchanges[0] === "refused (Invalid code verifier.)", "the first exchange, with the wrong verifier, was refused");
      check(exchanges.at(-1).startsWith("accepted") && exchanges.length === (spent ? 3 : 2), "then: " + exchanges.slice(1).join("; "));
    }
    burn = false; rtExpires = false;

    // Run 3: a scope left unticked. The login from before must be as it was.
    const before = fs.readFileSync(files[0], "utf8");
    r = await run("run 3: Gmail's box left unticked on Google's page", home, [], [(c) => address(c)], { ...ada, granted: (s) => s.replace("https://www.googleapis.com/auth/gmail.modify", "").replace(/ +/g, " ").trim() });
    check(r.code === 1 && /you did not grant https:\/\/www\.googleapis\.com\/auth\/gmail\.modify: nothing was kept/.test(r.err), "the program names the scope that is missing and keeps nothing, exit 1");
    check(fs.readFileSync(files[0], "utf8") === before && !/\.signin/.test(ls(path.join(home, ".config", "gws-accounts"))), "the login from before is as it was, and no staging directory is left");

    // No curl: the checks before the first prompt name it in one line, and the
    // person is asked for nothing. Only stubs of openssl and gws are on this
    // PATH, which is all those checks look for, and a stub that is run says so.
    // A missing curl had been a "could not reach" after the browser step.
    console.log("\n== no curl on PATH");
    const tools = path.join(root, "tools");
    fs.mkdirSync(tools);
    for (const t of ["openssl", "gws"]) fs.writeFileSync(path.join(tools, t), `#!/bin/sh\necho "rehearse: the ${t} stub was run" >&2\nexit 9\n`, { mode: 0o755 });
    const nc = cp.spawnSync("/bin/sh", [path.join(kit, "google-login.sh"), "gmail"], { env: { HOME: home, PATH: tools }, input: "", encoding: "utf8" });
    console.log(`  | ${nc.stderr.trim()}\n  (exit ${nc.status})`);
    check(nc.status === 1 && nc.stdout === "" && nc.stderr.trim().split("\n").length === 1 && /^google-login: needs curl on PATH/.test(nc.stderr), "with no curl the program says so in one line, asks for nothing and exits 1");
  } catch (e) {
    fails.push(String(e.stack || e));
    console.log(e);
  }
  server.close();
  console.log(fails.length ? `\nrehearse: ${fails.length} checks failed` : "\nrehearse: every check passed, and nothing was sent to Google");
  process.exit(fails.length ? 1 : 0);
});
