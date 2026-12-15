// A stand-in for the two Google hosts gws calls, for a probe in a throwaway
// container: the token endpoint (oauth2.googleapis.com/token) and the userinfo
// endpoint (www.googleapis.com/oauth2/v1/userinfo). An authorization code is
// exchanged for the account /tmp/who names (ada@example.com when none); the
// refresh token and the access token it hands out carry that account in their
// own text, so a later refresh and a userinfo call answer for the same account
// whatever /tmp/who says by then. While /tmp/revoked exists a refresh grant
// answers invalid_grant, as Google does for a refresh token that no longer
// works.
//
// For a sign-in whose page carried a PKCE challenge it behaves as Google does
// for a code issued with one. The probe plays Google's authorization step: it
// reads the page the login program printed and writes that page's challenge to
// /tmp/challenge, its redirect address to /tmp/redirect and its scopes to
// /tmp/scopes. While /tmp/challenge exists a code is exchanged only with a
// code_verifier whose S256 is that challenge, only once, and only with that
// redirect address; anything else answers invalid_grant. With no such file a
// code is exchanged as before, which is what a sign-in by gws's own page gets,
// since that page carries no challenge.
const https = require("https");
const fs = require("fs");
const cut = (s) => (s && s.length > 6 ? s.slice(0, 6) + "…" : s);
const who = () => { try { return fs.readFileSync("/tmp/who", "utf8").trim() || "ada@example.com"; } catch (e) { return "ada@example.com"; } };
const enc = (email) => email.replace(/@/g, "AT").replace(/\./g, "DOT");
const dec = (s) => s.replace(/AT/g, "@").replace(/DOT/g, ".");
const accountOf = (token) => dec((token || "").replace(/^.*standin-[a-z-]*-/, ""));
// /tmp/revoked, when it exists, lists the accounts whose refresh token no longer works, one a line; empty lists all.
const revoked = (account) => { try { const t = fs.readFileSync("/tmp/revoked", "utf8").trim(); return t === "" || t.split("\n").includes(account); } catch (e) { return false; } };
const crypto = require("crypto");
const read = (f) => { try { return fs.readFileSync(f, "utf8").trim(); } catch (e) { return ""; } };
const usedCodes = new Set();
const srv = https.createServer({ key: fs.readFileSync("/opt/standin/srv.key"), cert: fs.readFileSync("/opt/standin/srv.crt") }, (req, res) => {
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", () => {
    res.setHeader("content-type", "application/json");
    if (req.method === "POST" && req.url.startsWith("/token")) {
      const f = Object.fromEntries(new URLSearchParams(body));
      const seen = {};
      for (const k of Object.keys(f)) seen[k] = ["code", "client_secret", "refresh_token", "code_verifier"].includes(k) ? cut(f[k]) : f[k];
      console.log("TOKEN " + JSON.stringify(seen));
      if (f.grant_type === "authorization_code" && read("/tmp/challenge")) {
        let why = "";
        if (usedCodes.has(f.code)) why = "Bad Request";
        else if (!f.code_verifier) why = "Missing code verifier.";
        else if (crypto.createHash("sha256").update(f.code_verifier).digest("base64url") !== read("/tmp/challenge")) why = "Invalid code verifier.";
        else if (read("/tmp/redirect") && f.redirect_uri !== read("/tmp/redirect")) why = "redirect_uri_mismatch";
        console.log("PKCE " + (why ? "refused: " + why : "ok: S256(code_verifier) is the page's challenge"));
        if (why) {
          res.statusCode = 400;
          return res.end(JSON.stringify({ error: "invalid_grant", error_description: why }));
        }
        usedCodes.add(f.code);
      }
      if (f.grant_type === "refresh_token" && revoked(accountOf(f.refresh_token))) {
        res.statusCode = 400;
        return res.end(JSON.stringify({ error: "invalid_grant", error_description: "Token has been expired or revoked." }));
      }
      const account = f.grant_type === "refresh_token" ? accountOf(f.refresh_token) : who();
      const payload = Buffer.from(JSON.stringify({ email: account, email_verified: true })).toString("base64url");
      const out = { access_token: "ya29.standin-access-" + enc(account), expires_in: 3599,
        scope: read("/tmp/scopes") || "https://www.googleapis.com/auth/drive openid https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile",
        token_type: "Bearer", id_token: "eyJhbGciOiJub25lIn0." + payload + ".sig" };
      if (f.grant_type === "authorization_code") out.refresh_token = "1//standin-refresh-" + enc(account);
      return res.end(JSON.stringify(out));
    }
    if (req.url.startsWith("/oauth2/v1/userinfo") || req.url.startsWith("/oauth2/v2/userinfo")) {
      const account = accountOf((req.headers.authorization || "").replace(/^Bearer /, ""));
      console.log("USERINFO " + req.method + " " + req.url + " for " + account);
      return res.end(JSON.stringify({ id: "1", email: account, verified_email: true, name: "x" }));
    }
    console.log("OTHER " + req.method + " " + req.url);
    res.statusCode = 404; res.end("{}");
  });
});
srv.listen(443, "127.0.0.1", () => console.log("listening"));
