# Setting up Cloudflare

The connector wires Cloudflare into the yard as the declared source
`cloudflare`: the user's own account read through the Cloudflare API v4 —
accounts, zones, Workers scripts, Email Routing rules and destination
addresses, DNS records, tunnels and their routes, and cache rules — and
written to as wrangler writes it: a Worker uploaded from a file, a Worker
secret put from a secret file, an Email Routing rule made or edited to
send one address to a Worker, a DNS record made or edited, a tunnel's
whole configuration set, and a zone's whole set of cache rules set, each
write proposed and approved on its own card (step 5).

1. **The API token, in Cloudflare.** My Profile → API Tokens →
   Create Token → Create Custom Token (or the "Edit Cloudflare
   Workers" template, trimmed to this list), with exactly these
   minimum scopes, on one account and one zone, plus the user-scoped
   permission needed to read the token's own policy:
   - **API Tokens Read** (User; needed for GET
     `/user/tokens/<token_id>` to report this token's scopes)
   - **Workers Scripts Edit** (Account)
   - **Email Routing Addresses Read** (Account)
   - **Email Routing Rules Edit** (Zone)
   - **Zone Read** (Zone)

   Optional, by what you want to read:
   - **DNS Read** (Zone)
   - **Cloudflare Tunnel Read** (Account)
   - **Cache Rules Read** (Zone; Cloudflare's permission-groups API
     names this `Cache Settings Read`)

   Optional, by what you want to write (step 5):
   - **DNS Write** (Zone)
   - **Cloudflare Tunnel Write** (Account)
   - **Cache Rules Edit** (Zone; Cloudflare's permission-groups API
     names this `Cache Settings Write`)

   **DNS Write on a zone that carries mail or sign-in is control of
   that mail and sign-in: whoever writes its records can receive its
   mail and pass its domain checks. Give it only on the zones meant
   (for previews: the preview zone, not the zone your mail and
   accounts live on).**

   Account Resources: the one account. Zone Resources: the zones the
   token is meant for (not All zones). Each optional zone permission
   goes only on the zones it is meant for, and Cloudflare Tunnel Write
   only on the one account.
   API Tokens Read is a User permission; it is not an account-wide or
   zone-wide grant.
   The yard reads Workers scripts, destination addresses and tunnels
   under the account, Email Routing rules, DNS records and cache rules
   under the zone, and zones under the Zone Read permission. What the
   token may do is read back after setup, from the token itself
   (step 4): a scope it lacks shows there, beside this list. Copy the
   token once: Cloudflare shows it once.
2. **The setup card.** One run card carries the connector's whole setup:
   the connector, the token's place and a preset's grants. Have a crew
   member ask for it, and approve it, in footplate or in `yardr chat`
   (`ctrl+o`); a person sets up the connectors they want, one card each:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Set up Cloudflare for the yardmaster?
   C: The yardmaster reads the account, its zones, Workers scripts, Email Routing, DNS records, tunnels and cache rules.
   R: connector setup cloudflare --crew yardmaster --preset read --account new
   ASK
   ```
   The card shows the declaration whole and what the preset grants.
   Approving it applies the connector and grants the preset; the token
   is given after, on a secret card (`yardr bead ask <bead> - --secret
   cloudflare`), which keeps it as the source's secret in
   `~/.yardr/sources/cloudflare.env` (mode 0600, named in the answer,
   never the value). Until it is given, the calls fail with no
   credential. The token is in no call's arguments, then or later, and
   it is never taken from another source.
   By hand it is the operator's to type, starting with the connector:
   ```sh
   yardr connector apply cloudflare
   # applied connector cloudflare to the yard: 1 created, 0 changed, 0 unchanged
   # source cloudflare is declared: 19 calls under https://api.cloudflare.com/client/v4 (yardr source show cloudflare)
   yardr source key cloudflare           # CLOUDFLARE_API_TOKEN, typed unseen
   ```
3. **The grants.** A connector of kind source asks none at import, so
   what a crew member may call is named on the setup card as one
   preset (`--preset`). The connector's preset, as `yardr connector show cloudflare`
   prints it numbered:
   1. `read`: every read call — the token verified and read with
      its scopes, accounts and zones listed, Workers scripts,
      Email Routing rules and addresses, DNS records, tunnels and
      their routes, and cache rules read — and it covers
      any read call the source is later given; writes nothing.
   2. `deploy`: every read, and four update calls — a Worker
      uploaded, a Worker secret put, and an Email Routing rule
      made or edited. It covers no DNS, tunnel or cache rule write:
      no preset grants those, and each goes on its own card
      (step 5). Whoever holds it makes those calls with no
      card of their own, so offering it makes this setup card a
      strong one: approving it hands those calls out for good, and
      the hosted web asks a fresh sign-in for it.

   By hand it is the operator's to type:
   ```sh
   yardr source grant cloudflare read --crew yardmaster
   ```
4. **Check it, and pick the account and zone.** The check verifies
   the stored token; the reads then name what the token can read:
   ```sh
   yardr source check cloudflare
   # cloudflare: credential: CLOUDFLARE_API_TOKEN is set in ~/.yardr/sources/cloudflare.env
   # cloudflare: check call verify (GET /user/tokens/verify): 200 in …ms, … bytes
   # cloudflare: success: true
   # cloudflare: result: {"id":"<token id>","status":"active"}
   yardr call cloudflare accounts
   yardr call cloudflare zones
   yardr call cloudflare token token_id=<the id verify showed>
   ```
   `token` answers the token's policies: the scopes Cloudflare
   reports for it, to set beside step 1's five (plus any optional
   read scopes added there). A scope the token
   lacks is the one its policies do not name. Then, with
   the account and zone picked from the lists:
   ```sh
   yardr call cloudflare workers account=<account id>
   yardr call cloudflare email_rules zone=<zone id>
   yardr call cloudflare email_addresses account=<account id>
   yardr call cloudflare dns_records zone=<zone id>
   yardr call cloudflare tunnels account=<account id>
   yardr call cloudflare tunnel_config account=<account id> tunnel=<tunnel id from tunnels>
   yardr call cloudflare cache_rules zone=<zone id>
   ```
   The list calls answer Cloudflare's envelope after its selection:
   `success`, the `result` list, and `result_info`. `tunnel_config` and
   `cache_rules` answer `success` and `result` (`result.config.ingress`
   lists the tunnel's published application routes, and `result.rules`
   lists the zone's cache rules). A zone with no cache rule may answer
   an error (not found) rather than an empty list; that means "no rule".
   A read the token may not make answers 403 there, with the call named;
   remake the token with the missing scope (step 1) and give it
   again (step 2).
5. **The writes, each on its own card.** A write to Cloudflare is
   proposed as one call and approved on one card; the card shows
   what the call sends. A crew member who may not make the call
   proposes it, and the operator approves it where the card's
   weight is approved (a strong card in a terminal, in footplate,
   or in the hosted web after a fresh sign-in):
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Upload the Worker?
   C: The card shows the file's SHA-256 digest; those bytes are what is sent.
   R: call cloudflare worker_upload account=<account id> name=<worker> script=<file>
   ASK
   yardr bead ask <bead> - <<'ASK'
   Q: Put the Worker's secret?
   C: The yard reads the value from the secret file when the approved call is made.
   R: call cloudflare worker_secret account=<account id> name=<worker> secret=<SECRET_NAME> value=<secret file>
   ASK
   yardr bead ask <bead> - <<'ASK'
   Q: Send mail to the Worker?
   C: Mail to the address is then handed to the Worker.
   R: call cloudflare email_rule zone=<zone id> address=<address> worker=<worker>
   ASK
   ```
   The upload card shows the file's SHA-256 digest; those bytes
   are what is sent, and a changed file is a new card. The secret
   card shows the secret's name and the file's name alone; the
   yard reads the value from that file when the approved call is
   made, and the value stands in no card, note or record. To send
   an address to a Worker where a rule for it stands, list the
   rules first (`email_rules`) and edit the standing rule rather
   than making a second: `R: call cloudflare email_rule_edit
   zone=<zone id> rule=<rule id> address=<address> worker=<worker>`.

   A DNS record is made, or a standing one edited (its id from
   `dns_records`), one record to a card; `proxied` is `true` or
   `false`, and `comment` is a note of up to 100 characters:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Point preview.example.com at the tunnel?
   C: A proxied CNAME to the tunnel, in the preview zone.
   R: call cloudflare dns_record zone=<zone id> type=CNAME name=preview.example.com content=<tunnel id>.cfargotunnel.com proxied=true comment=previews
   ASK
   yardr bead ask <bead> - <<'ASK'
   Q: Stop proxying preview.example.com?
   C: The standing record keeps its name and target; proxied turns off.
   R: call cloudflare dns_record_edit zone=<zone id> record=<record id> type=CNAME name=preview.example.com content=<tunnel id>.cfargotunnel.com proxied=false comment=previews
   ASK
   ```
   Types are A, AAAA, CNAME and TXT; the TTL is automatic.

   A tunnel's configuration and a zone's cache rules are each set
   whole, from a JSON file: **the call replaces every route of the
   tunnel, or every cache rule of the zone, and what the file leaves
   out is deleted.** So start from the read. For a tunnel, call
   `tunnel_config` and write the file from its `result.config`, as
   `{"config":{"ingress":[…]}}`: every hostname the tunnel serves is
   in it, the new one beside them, and the last rule is the catch-all
   `{"service":"http_status:404"}`. For cache rules, call
   `cache_rules` and write the file from its `result.rules`, as
   `{"rules":[…]}`, the rules the zone has kept with the new one. The
   rule a preview zone needs, so that nothing it serves is cached:
   ```json
   {"rules":[{"description":"previews: never cache","expression":"true","action":"set_cache_settings","action_parameters":{"cache":false}}]}
   ```
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Add preview.example.com to the tunnel?
   C: The card shows the file's SHA-256 digest; the file lists every route the tunnel keeps, the new one with them.
   R: call cloudflare tunnel_config_set account=<account id> tunnel=<tunnel id> config=<file>
   ASK
   yardr bead ask <bead> - <<'ASK'
   Q: Never cache the preview zone?
   C: The card shows the file's SHA-256 digest; the file holds every cache rule the zone keeps.
   R: call cloudflare cache_rules_set zone=<zone id> rules=<file>
   ASK
   ```
   The file is parsed as JSON before the call, and one that does
   not parse is refused with nothing sent; the bytes the card's
   digest names are what is sent, as `application/json`, and a
   changed file is a new card.

   The operator may also make each call at a terminal without a
   card: `yardr call cloudflare <call> …`.

What is not there, on purpose: deleting a Worker, a secret, an Email
Routing rule, a DNS record, a tunnel or a cache rule (a route or a rule
leaves only when a whole configuration set without it is approved);
DNS types other than A, AAAA, CNAME and TXT; other Cloudflare products
(R2, Pages, Access, WAF, the registrar) and making a zone; wrangler
itself; a preset that grants the DNS, tunnel or cache rule writes; and
no credential but the one token.
