# Invite a person from footplate and the web: from the operator's tap to the person's first device

Design yardr-efar, proposed 2026-12-09. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

**Not yet tried on a real hosted yard.** Everything below about a hosted yard is read from code or tried on stand-ins. The hosted first-device road is unverified until bead 10 passes.

**In short.** Two new calls, and no new way to admit anyone. `InviteTeammate` files the invite card, and the operator approves it as today. The edge says whether it mailed, so the operator is told when none went. A row says invited, accepted or paired. The first device is the pairing card the yard already has: the person files and approves their own on pages of the yard's web that show nothing else of the yard, after a fresh sign-in, as you decided on 11 November. An operator who sits with them files a card to themself and approves that. A second new call, `DevicePairAsk`, files either card. The edge opens one narrow door for a hosted yard's members, onto those pages alone and onto no bead page, and its dead member pairing door goes. Footplate desktop comes first and the phones last.

## Questions for the operator

Five. Each ends with my pick and what it costs.

**1. One tap or two for an invite?**
Two: file the card, then approve it. (A *card* is a command put to a person to approve.) One call that did both would be a second way to admit a person, with its own copy of the approval's gate. I pick two. *Costs:* one more tap.

**2. Who pairs a new person's first device on a hosted yard?**
You answered this in yardr-6maq, asks 23621 and 23622 (11 November). A hosted user may approve their own first device on the yard's web after a fresh sign-in (the edge asks them to sign in again just now). The hosted web may draw the pairing QR although the service that carries it can read it.

- (a) Keep both answers. The person files and approves their own card on pages of the yard's web made for it, which show them nothing else of the yard. An operator who sits with them files a card to themself instead, and approves it from the web, a sealed device (one whose calls the edge carries but cannot read) or a terminal. Only the one a card is asked of may approve it.
- (b) The operator's sealed device only. **This changes your answer to 23621 and 23622.** You would lose a person pairing without waiting for the operator, and the QR in the hosted web. You would gain no new door at the edge, and a code the service cannot read.

I pick (a). *Costs:* a new narrow door at the edge. A hosted yard's member reaches four requests under `/pairing` and the yard's stylesheet and scripts, and no bead page (section 3.4). It is unproven until bead 10 passes, and a member invited to a mistyped address pairs a device unseen.

**3. May the app beads start before the hosted road is proven?**
(a) Beads 1 to 9 start now. Footplate desktop's invite form and list, and the yard's People page, use only what exists and what is tried on stand-ins. The buttons that open a pairing (beads 11 and 12) and the phones (14 and 15) wait for bead 10, which proves the road. (b) All wait. (c) All start. I pick (a). *Costs:* desktop and the web each land in two pieces, the list and form first and the Pair button after the proof, and the phones come last.

**4. Take the edge's member pairing door out?**
It has been dead since yardr v0.17.0 (9 November), whose `/pairing` page opens nothing. No shipped app calls it. (a) Remove it once bead 10 passes. (b) Keep it. I pick (a). *Costs:* a member of a connected yard older than v0.17.0 loses a door that nothing calls; the operator updates yardr or pairs them at the terminal (section 3.7).

**5. May a person invited as an operator approve their own first device?**
Your answers spoke of a member with no device. An invite to a mistyped address admits whoever owns it. As a member they pair a device and have a member's powers. As an operator they could approve any card. (a) The same as a member. (b) An operator approves an invited operator's first device. I pick (b). *Costs:* about ten lines in `internal/store`, which stands at its ceiling, and an invited operator waits for the one who invited them.

**Words used below.** A *teammate* is a person invited by mail. The *edge* is the service in front of yards, where people have accounts. A *hosted* yard is one the edge made and runs; a *connected* yard is the operator's own machine linked to it. A *device* is a program of one user that calls the yard with a token. A *pairing* is the ten-minute, one-use code that gives a device its token. The invite and pairing cards weigh *trust*, one of the two strong classes, so a client that approves one says its person saw the weight.

## 1. The question

"I would like to investigate what the process is of inviting a new user to a yard, the reason I'm asking is that I think we need a way to do this in footplate and webui." (mckean, 9 December 2026.)

The whole road, not the button. The operator starts an invite from footplate desktop, a phone and the web. The person gets a mail, or the operator is told plainly that none went. The person accepts. Their first device is paired without the operator at the yard's machine where that can be made safe, or in the shortest honest step where it cannot.

## 2. What exists today

**The road.** An operator, or a crew member for them, files the card `user invite <name> --email <address> [--role operator] [--crew-talk yes|no]` with `yardr bead ask` (`internal/store/runask_teammate.go`). Approval adds the user and the `web_jwt_users` mapping, then the server reports `member add` to the edge (`internal/server/carry_teammate.go`). The edge (`yardr-hosted`, `provisioner/member.go`) makes or finds the account and mails a set-password link. The person opens the edge's `/ready` page and presses Accept. They then have no device.

**The bead's seven lines, checked against the code.**

- Line 1 holds. An invite is a run card only, though `UninviteTeammate` and `Teammates` exist, so removal has a filing call and invite has none.
- Line 2 holds. A self-run web refuses every weighty card (docs/web.md).
- Line 3 had a gap. The edge also sends no mail for an active row and for a repeat inside its one-hour cooldown (`memberMailCooldown`). Its 200 has no mail field, and the yard's `Client.MemberAdd` reads no body on a 200, so nothing tells the operator.
- Line 4 holds.
- Line 5 fails as a limit. A pairing card (`user device pair <user> <device>`, `runask_devicepair.go`) already opens a pairing when the one it is asked of approves, the person or an operator, and answers the QR to the approver alone. What stops it is filing: the generic path refuses whoever may run the command themselves ("needs no approval: run it yourself", `checkDevicePair`), and a hosted operator has no machine to run it on. In practice only the yardmaster can file it.
- Line 6 holds with one addition. Footplate desktop has the Teammates list, Remove and the invite card, and no Invite. The phones have no teammate code, though both draw a pairing card's QR. The yard's web has no form, and its Crew page has a People section: every other user, by name, to write to, with no role, address or state.
- Line 7 is certain, not likely (section 3.7).

**Two earlier decisions frame the first device.**

- *Ask 20536, 5 November* (device-e2e design). A page or QR that crosses the edge can be rewritten there, so the member's self-service pairing page ended.
- *Asks 23621 and 23622, 11 November* (yardr-6maq). Pairing is a card for every user. A hosted user approves their own first device on the yard's web under a fresh sign-in, and the hosted web draws the QR in the approval's own response, with the card saying first that the carrier could use the code. The yard's half is built (`pairingOwn`, `pairingApproved` in `internal/web`). The edge's half never followed. `serveSession` in the router still refuses a member's browser ("the web view is the owner's alone"), by the earlier hosted yard apps design (yardr-hosted-x9wd, 4 November).

**What a member reads where the yard's web admits them: everything.** The core lets every user see every bead (`ruleSee`, `internal/store/policy.go`; docs/users.md says the same of a device). So `beadPage` (`internal/web/beadpage.go`) draws any bead with its notes, sessions and history, and `askPage` (`bead_asks.go`) the words of any ask on it. The shell round a page (`window`, `shell.html`) reads the yard for its rail and list and opens the `/events` stream. The approval's QR page links back to the bead. Only the edge's refusal keeps a hosted yard's member from all of that.

**What was tried.**

- *First pass, stand-ins only* (two scratch tests, not committed). On a throwaway yard with the stand-in edge, an invite carried and the teammate listed with no device. The operator's own filing of `user device pair eve phone` was refused as above. Filed as the yardmaster, the card read "eve has no device yet: this one is their first", and a weighed approval answered the QR `<address>#<code>#<handle/name>#<channel key>` and kept only a safe sentence. A sealed redemption presented as another user got `wrong_code`; as eve it paired.
- *First pass, a copy of the router's test fixture.* The member door says `422 … no pairing was opened or ended`. A member's request for any page of the yard's web gets `403 the web view is the owner's alone`. For a pairing the yard opened itself, the edge refuses a plain `{"code": …}` from an active member and forwards a sealed body and a PAKE start.
- *Second pass.* The yard's web tests that approve a pairing card pass at this commit: `TestWebStrongCardChallengeAndReturn/pairing_approval_answers_in_its_response` (a signed-in user approves their own card under a fresh sign-in and gets the QR page, marked no-store and gone on the next visit) and `TestWebMemberOwnUserkeyCard`.
- *Third pass, after the second critique* (two scratch tests in `internal/web`, not committed). A signed-in member who is no operator fetched an unrelated bead, its JSON and an ask asked of the operator. Every one answered 200, with the title, the note's words, the sessions and history, and the ask's question. A second test read the member's pairing page and the QR page after a fresh sign-in, both drawn in the full shell. Neither held another bead's title. The pairing page named the settings pages, the QR page named the depot and its open count, and both opened the `/events` stream.

**Only read.** The edge's `giftedPairing`, `MemberAdd` and `reaskRecoveryMail`; the router's refusal of a member and its sign-in again (`serveReauth`, which takes any one path of the origin); the phone apps and desktop's screens; the edge's pages and the Kratos mail; real mail; the sealed channel over the link (it has tests of its own); a phone scanning the QR. **Not tried: any real hosted yard.** Approving a card there is the operator's act, and bead 10 is how the road gets tried on a real stack.

## 3. The proposal

### 3.1 The road, on a hosted yard, from footplate desktop

1. In Teammates the operator presses **Invite**. A form asks for name, address, role and crew-talk, and shows the yard's own sentences for the choices as they change (3.6). **Review** files the card and opens it.
2. The operator reads the card and approves. The yard carries it out.
3. The card's result says whether mail went (3.3).
4. The person follows the mail, sets a password, signs in at the edge and presses Accept. The page now says what comes next and links to the yard's pairing page.
5. The teammate's row reads *invited*, then *accepted, no device yet*, then *paired* (3.5).
6. On the yard's pairing page the person names a device and approves the card it files, signing in again. The QR draws. They scan it with the app within ten minutes. If they cannot, the operator presses **Pair a device** on the row (bead 11 on desktop, bead 12 on the web), approves, and shows the QR.

Two taps invite (Review, Approve). Two more, and a sign-in, pair the person.

### 3.2 Two calls that file cards

**`InviteTeammate`**, beside `UninviteTeammate`, files the invite card on a new bead addressed to the operator, as the caller, and answers `{bead, ask}`. It runs `parseUserInvite`, so the argv is the card's one stored form. Approval stays `ApproveAsk` or `ActCard approve`. It is held to the rule of an approval, as yardr-jk5e and yardr-shby left it (`internal/rpc/userclear.go`): taken over https or from the yard's own machine, never from the router's peer, and down the edge link only from an operator's paired device.

Filing and approving in one call is left out (question 1). The yardmaster still may not invite for the operator (design yardr-m90n, section 3.3). Its delegated list is untouched, and an agent's pane that calls this only proposes, as `bead ask` does.

With `preview: true` the call files nothing and answers the card's own sentences and refusals (name taken, address mapped, no edge). The form calls it as the operator types. The card is read again at filing and at approval, so a stale preview admits no one.

**`DevicePairAsk(user, device, to)`** files the pairing card as the yard (`store.WithYardRunAsk`, as `ProviderStep` does), with `requested_by` the caller.

- A pairing is the person's own command, so `to` is the person or an operator, and only the one asked may approve it (`mayApproveOwn`).
- The person's own page files it to them, because the yard's web lets a user approve only a card asked of them (`pairingOwn`). An operator who sits with them files it to themself.
- An operator may file for anyone and a user for themself. A user filing for another is refused.
- The card stands on a new bead of its own, as `UninviteTeammate`'s does, and the call answers `{bead, ask}`. A member's pages never read that bead (3.4).
- It files as the yard because the generic path refuses an asker who may run the command themselves, and an operator may. A card asked by the yard reads as the yard's own, so the call is refused from an agent or crew pane.
- If a card to the same one for that user is open, it answers that card and files no second. The card approved first opens the pairing, and the other then reads stale and is asked again if wanted.

The approval is the gate. One gap closes with the call: `DevicePairCloseSelf` serves only the pairing's own user, so an operator cannot end a pairing they opened for someone else, and a wrong device name costs ten minutes.

### 3.3 Mail, every time or told plainly

The edge's answer to `member add` gains `mail`, and `mailed` where a mail went. Five values, each read from a branch of `MemberAdd` or `reaskRecoveryMail`:

- `sent`. A new account, or a removed row's own account, was asked for the mail; or an invited row past its cooldown with an unverified account was asked again. *The card says:* "the edge mailed eve@example.net a link to set a password, at 10:12."
- `account`. The address holds a verified account (a new row, or an invited row past its cooldown), so no mail is needed. *The card says:* "the edge sent no mail: eve@example.net has an account there already. They sign in with it and find the invite waiting on the edge's page; tell them."
- `recent`. A repeat report for an invited row whose last mail went under an hour ago. *The card says:* "the edge had mailed eve@example.net at 10:12, so it sent no second; that link is still good. If they cannot find it, they can ask for another on the edge's sign-in page."
- `active`. A repeat report for a row the person has accepted already, as when a lost answer made the yard report again. *The card says:* "the edge sent no mail: eve@example.net already accepted this invite and nothing waits for them to accept. They can pair a device."
- `none`. Any other early return: the recorded account is gone, or another account holds the address now. *The card says:* "the edge sent no mail and does not say why; ask the service operator."

An edge that does not answer the field gives "the edge did not say whether it sent mail". Refusals and deferrals already speak: an unverified stray account at the address fails the card with the edge's words, and a hold on the hour's mail leaves the card reading "not yet at the edge" while the report is tried again. The card's third sentence changes in bead 2, since today it promises a mail the edge sometimes does not send. A row that reads invited with no mail time is shown as "invited, no mail sent: they may have an account already".

### 3.4 The first device (unverified on a real hosted yard)

A pairing is a card, and where its QR is drawn decides who can read the code. The doors, from the most private:

- *The yard's own machine*, `yardr user device pair eve phone --qr`. Nothing crosses the edge.
- *The operator's sealed device.* The approval and its answer cross as ciphertext.
- *The hosted web*, approved by the operator or by the person under a fresh sign-in. The QR is drawn in the approval's response, which the service carries and can read. You accepted that in 23622, and the card says so before approval.
- *A plain device*, one with no channel key. Also readable.

**Who may approve.** Only the one the card is asked of: the person, from the hosted web or a device they hold, or an operator, from any door (question 2). A card asked of the person never waits for an operator.

**What the person's code is worth.** The yard redeems a code for the pairing's user alone, and the edge names the account that presents it, so a code handed to another account pairs nothing (tried for a sealed redemption). The QR carries the yard's channel key, so a scanned QR is redeemed in a sealed handshake the edge cannot read. A typed code pairs plainly: the edge forwards it for connected and vps yards and refuses it for a docker yard with an active member (`giftedPairing`). So on a docker yard the person scans.

**Pages a member may read, and a door that opens on them alone.** The yard's web is no second line for what a member reads. Section 2 says a member reads everything there, and the member I tried did. So the door names no bead page, and a member's own card is drawn without one. The card's approval on the bead page stays the operator's, who reads all of it anyway.

*On the yard,* `/pairing` stops being a notice and becomes four requests, each the viewer's own and nothing more:

- `GET /pairing` draws a form that names a device, and the viewer's open pairing cards.
- `POST /pairing` files the viewer's own card (`DevicePairAsk`, asked of themself) and draws the page again with it. It files only for a viewer with no device, and only on a hosted yard, since only a hosted yard approves a weighty card on its web; elsewhere it says to ask the operator.
- `POST /pairing/<ask>` starts the approval of the viewer's own card: the fresh sign-in.
- `GET /pairing/fresh/<ask>/<state>` takes the sign-in's return, approves, and answers with the QR.

Four rules hold for all of them:

- *Their own card.* It is found in the viewer's own queue (`UserAsks`) and must be a device pairing asked of them for them (`pairingOwn`). An ask that is another's, is no pairing, or does not exist answers in the same words, so a guessed number says nothing.
- *No bead.* The card is drawn from the ask's words with the bead page's card partial, with no bead title, stage or topic. No page links to a bead: the QR page's "Back to the bead" goes.
- *One approval.* They use the bead page's own (the one-use state, the witness, `approveNow`) and take the bead from the stored challenge, never from the URL. Two parameters are new: where the return lands, and which page redraws on a refusal.
- *A bare shell.* They draw in the error pages' form: the yard's name, the rail without counts, no list and no `/events` stream. The full shell I tried named the depot and its count. The rail's tiles still lead to pages the edge refuses a member, who then reads its refusal; drawing the chip alone is a few template lines if wanted.

*At the edge,* `serveSession` refuses a member's browser today. The door admits an active member of a **hosted** yard (a row whose backend is not `connected`) to those four requests and to `GET /assets/<file>`, and to nothing else: no `/beads/…`, `/events`, `/blobs`, `/talk`, `/crew` or `/config`. The path is matched exactly, as the yard will see it with `/y/<name>` taken off, so a dot segment, an encoded slash, a trailing slash or another method is refused. The token carries the member's own email, never the owner's. A connected yard's web stays the owner's alone. Its operator has the yard's own machine, and its web approves no weighty card.

*Tests, row by row.* At the edge (bead 9): a real bead's page, its ask page, a made-up id, `/events`, `/blobs/…`, `/crew`, `/pairing/../beads/<id>`, `/pairing/%2e%2e/beads/<id>`, `/pairing/<ask>/x` and a PUT to `/pairing`, each refused in the `/y/<name>/` form and the root form; an invited, a removed and another yard's member; a connected yard. On the yard (bead 7): a bead and an ask of the operator's with distinctive words, held by none of a member's four responses; another user's card, a card that is no pairing and a number that is no ask, each answered alike.

**What stays out of reach.** A yard has one pairing open at a time, so two people pair one after the other, the second told in the pairing's words. A person who closes the QR page too soon waits out its ten minutes and asks again; on a hosted yard no one can end a pairing sooner, since the one who opened it has no device yet. A person with only a phone cannot scan its own screen; they ask the operator, who pairs them from Teammates.

### 3.5 What each surface shows

**The roster is every user.** A mapped address joins a row; it does not make one. Each surface reads `Users` (every user: name, role) and `Teammates` (one row per mapped address, with devices), and joins them by name. On a hosted yard the owner's own address is mapped too, so the owner is a row. A user with no address reads "no address", and their devices are read with `Devices(user)` when the row opens.

*Who is in the yard* is `Users`. *Paired* is a device on the row. *Invited* and *accepted* are the edge's word, and nothing at the yard records the accept. So the edge gains a signed read, `POST /member/state`, answering the yard's own rows as `{email, state: invited | active | removed, mailed}`. `Teammates` gains `state` (`invited`, `accepted`, `paired` or `unknown`) and `mailed`, asked at most once a minute as `limits.Reader` coalesces (`unknown` when the edge is down or old). One function at the yard words each state, so no client words them alike by luck.

- **Footplate desktop.** Today Teammates lists only mapped addresses. It lists every user, with the state and mail line on mapped rows, and **Pair a device** on an accepted or unknown row with no device (bead 11, after the proof).
- **Android and iOS.** The same list, later. Today they have nothing for teammates.
- **A hosted yard's web.** A People page, the operator's alone, with the same list and the invite form, and after the proof the same **Pair a device** button (bead 12). The form files the card and lands on its bead page, where the existing fresh sign-in approves it. The Crew page's People section stays as it is: every other user, to write to.
- **A self-run yard's web.** The same page, read-only. It has no sign-in for weighty cards, so a form there would file a card that footplate or the terminal approves. A yard with no edge cannot invite at all, so its rows are `Users` and any address mapped by hand.
- **The edge's web.** No roster and no form. It is the invited person's side: their invites, Accept, and now where to pair. Admission is proposed at the yard, never by the edge.

### 3.6 Roles and crew-talk, in the card's own words

The form words nothing itself. It has a role choice, Member or Operator, and a crew-talk choice for Member only, since an operator always may. Under them stand the preview's sentences, which are the card's own ("eve can write to no crew member on the operator's subscription. They are marked own-login-only…"). They depend on the yard's crew and routes, so three clients could not word them alike. The defaults are the card's: member, crew-talk no. The card's last sentence, "gets no web view: the edge refuses a member, and they come in by a paired device", changes in bead 12, after the proof, to say a member of a hosted yard reaches its pairing page and nothing else of its web.

### 3.7 The dead door goes, and what that breaks

The edge's `POST /user/pairing` (`pairing.go`, `memberPairingLocks`, the provisioner's `member-open` and `member-spend`) asks the yard's `/pairing` page to open a pairing for a member. Since yardr v0.17.0 that page opens nothing, so the door answers 422 against every current yard. It cannot be mended inside ask 20536, because its code would cross the router. The yardr the edge builds hosted yards from (`image/versions.txt`) contains that change, so no hosted yard answers it.

**What breaks.** A connected yard older than v0.17.0 still opens a pairing at `/pairing`. For such a yard, once the door is gone the edge answers 404 to a member's `POST /user/pairing`, and the member can no longer open their own pairing through the edge. No shipped app makes that call (desktop's `open_pairing_hosted` is `#[cfg(test)]`; the phones have none), so only a hand-made call stops. **The operator** updates yardr to v0.17.0 or later and pairs the member with the pairing card, or pairs them at the terminal. The owner's own pairing on `/ready` stays, as does the gift check of a code the edge opened.

The yard's `/pairing` page stays and is given a job (bead 7). The old door goes last (bead 13), after bead 10 shows the new road works.

## 4. Left out

- **A pairing filed as a follow-on of the invite.** The code is made at approval, so a card could wait. But the device's name and the person's readiness are unknown at invite time, and the card would wait in a list the person cannot reach before they accept.
- **Telling the operator when a person accepts.** That is a new way for the edge to speak to the yard, and trust in its word. The row says it when looked at. Ask again once the list is in use.
- **Opening the whole web view to members.** The door is four requests and the yard's stylesheet and scripts. The rest stays the owner's.
- **Scoping the bead page to a member's own cards.** It would change what members read on every yard whose gateway admits them, and today they read everything (section 2). Pages for the one card change nothing there.
- **A scope in the member's token that the yard enforces as a second line.** The yard cannot tell a request that came by the door from one a gateway of its own sent, where members read beads on purpose. A claim for it is a second mechanism across two repositories; the door's list is short and tested row by row. Ask again if the list grows.
- **A member's other own card, their address in a source.** docs/web.md lets a member approve it on the bead page. The door admits no bead page, so the edge keeps it out of a member's reach, as it does today.
- **A form on a self-run yard's web, and an invite form on the edge's.** Section 3.5 gives the reasons.
- **Relaxing "run it yourself" for devices.** The check reads the actor's role, not the door. A call that files as the yard touches no other card.
- **Tightening `UninviteTeammate` to refuse the router's peer, as the new calls do.** It files and approves nothing. A one-line bead if wanted.
- **A terminal verb `yardr user invite`.** The bead did not ask for that surface. A verb that files the same card is about 50 lines in `internal/cli`, which has no ceiling.
- **A link that opens the app on the same phone** for a person with only a phone. The apps would have to take it. Later.

## 5. Open questions

They are at the top of this document, so a phone reader meets them first.

## 6. The beads it would become

In the order they would land. Lines are estimates. Beads 1 to 9 may start now (question 3). Bead 10 is the proof the questions refer to, and beads 11 to 15 wait for it.

**1. yardr-hosted: Say in the member add's answer whether the edge mailed, and why not.**

- *Goal:* the `mail` and `mailed` fields of 3.3.
- *Look:* `provisioner/member.go` (`MemberAdd`, `reaskRecoveryMail`, `ServeMemberAdd`), `router/memberreport.go` (`memberAnswer`).
- *Done when:* the 200 says `sent`, `account`, `recent`, `active` or `none` for each branch, each tested. The branches are: new account; removed row's own account; verified account; invited row inside the cooldown, past it with an unverified account, past it with a verified one, and past it with no or another account; active row. The README says so.
- *Lines:* product +60, tests +110, docs +20. *Depends on:* nothing.

**2. yardr: Tell the operator on the invite card whether the edge mailed.**

- *Goal:* 3.3 at the yard.
- *Look:* `edgelink.MemberAdd`, `carryInvite`, `userInviteCard` (third sentence), `internal/standin/edge.go`.
- *Done when:* each of the five answers, and an edge that stays silent, reads in the card's result in the words of 3.3; the third sentence no longer promises a mail for a verified address; `docs/users.md` says so.
- *Lines:* edgelink +30, `internal/server` +20 (room 591), standin +10, tests +80, docs +15, no net store lines. *Depends on:* nothing; bead 1 for the real words.

**3. yardr: File an invite, or a pairing card, from a person's device.**

- *Goal:* `InviteTeammate` (with `preview`), `DevicePairAsk` and the opener ending its own pairing (3.2).
- *Look:* `store/teammates.go` (`UninviteTeammate` is the model), `store/devicepair.go` (`DevicePairCloseSelf`), `store/runask_devicepair.go` (`checkDevicePair`), `rpc/providerstep.go`, `rpc/userclear.go`, `rpc/access.go`.
- *Done when:* both calls are in `Calls`, with transport rows for the router's peer and for plain http as `UninviteTeammate`'s are; a preview files nothing.
- `DevicePairAsk` files as the yard with `requested_by`, to the person or to an operator (`to`); answers the open card to the same one instead of filing a second; is refused from an agent or crew pane; files for anyone from an operator and for themself from a user; and refuses a user filing for another.
- The yardmaster's delegated list is unchanged and pinned. `docs/api.md` is regenerated. If question 5 is (b), an invited operator's own approval of their first device is refused in the pairing's words, and a card to them for it is not filed.
- *Lines:* `internal/store` +115 (raise about 115; +10 for question 5), `internal/rpc` +8 (raise 8), tests +300, docs +120. *Depends on:* nothing.

**4. yardr-hosted: Answer a yard's read of its members' states.**

- *Goal:* `POST /member/state` of 3.5.
- *Look:* `router/memberreport.go` for the signed door, `edgemap.MembershipsForYard`.
- *Done when:* a yard signed by its own key gets its rows and no other yard's, no mail count is spent, and replay and a bad signature answer as `member add` does.
- *Lines:* product +80, tests +110, docs +30. *Depends on:* nothing.

**5. yardr: Show invited, accepted and paired in Teammates.**

- *Goal:* `Teammate.State` and `Mailed`, filled by a hook the server gives the store (`SetPairAddress` is the pattern).
- *Look:* `store/teammates.go`, `internal/server`, `edgelink`.
- *Done when:* a mapped row says `invited` or `accepted` from the edge's word and `paired` where it has a device; a down or old edge gives `unknown` and the call still answers; `Users` is unchanged; `docs/api.md` is regenerated.
- *Lines:* `internal/store` +35 (raise 35), `internal/server` +70, edgelink +40, standin +25, tests +150. *Depends on:* 4, for anything but `unknown`.

**6. footplate: Invite a teammate, and see who is invited, accepted or paired.**

- *Goal:* 3.1 steps 1 to 3 and 5, and the roster of 3.5.
- *Look:* `src/api.rs` (`teammates`, `uninvite_teammate`), `src/window/asks.rs` (the Remove filing), `src/window/ask.rs` (the invite card), `src/model.rs` (`teammate_state`, `teammates_summary`).
- *Done when:* the screen lists every user (`Users` joined to `Teammates` by name) with the state words and the mail line on mapped rows; Invite shows the preview's sentences live, and Review files and opens the card; each is tested against a fake yard; a shot of the form and the list is on the note.
- *Lines:* about +480 product, +560 tests, +40 docs. *Depends on:* 3; it needs 5 only for states other than `unknown`.

**7. yardr: Give a person pages of their own on the yard's web for their first device.**

- *Goal:* the four requests of 3.4. `/pairing` stops being a notice and files and approves the viewer's own card, and reads no bead.
- *Look:* `internal/web/pairing.go` and `templates/pairing.html` (the notice), `approve.go` (`pairingOwn`, `approveStrong`, `handleFresh`, `consumeFresh`), `pairingapproved.go` and its template, `server.go` (`respond`, `bare`, `window`), `internal/store/decisions.go` (`UserAsks`); docs/web.md.
- *Done when:*
  - the four requests answer as 3.4 says, in the bare shell (a flag on the page that `respond` reads, as it reads the error template today), with no `/events` stream and no link to a bead, and each POST keeps the same-origin check the notice page's has;
  - the page finds a card in the viewer's own queue, and it must be a pairing asked of them for them. Another user's card, a card that is no pairing and a number that is no ask answer in the same words. A test puts a bead and an ask of the operator's with distinctive words on the yard, and finds none of them in any response;
  - `POST /pairing` files through `DevicePairAsk` for the viewer only, only while they have no device, and only on a hosted yard; elsewhere it files nothing and says to ask the operator;
  - the sign-in is the bead page's own, and the return takes the bead from the stored challenge. A return as another user, a stale sign-in, a state never minted and a replay each approve nothing, and the QR page is the approval's response alone, kept nowhere;
  - the bead page's own approval and its tests pass untouched, and docs/web.md's `/pairing` row says what the page does now.
- *Lines:* `internal/web` about +170 product, +330 tests, docs +50, templates +70. `server.go` stands at 940 of its 1,000 lines and takes about 10 (`sh .yardr/test sizes` says so). *Depends on:* 3.

**8. yardr: A People page on the yard's web.**

- *Goal:* the web rows of 3.5 and, on a hosted yard, the invite form.
- *Look:* `internal/web/crew.go` and `list.go` for a page of this shape, `approve.go` for the fresh sign-in.
- *Done when:* the list reads as footplate's does; the operator alone sees it and a member is refused; on a hosted yard the form files the invite card and lands on its bead page; a yard's web with no gateway shows the list read-only. The row's Pair a device button is bead 12, after the proof.
- *Lines:* about +240 product, +240 tests, +50 docs. *Depends on:* 3 and 5.

**9. yardr-hosted: Let a member of a hosted yard reach its pairing pages and nothing else of its web, and say on the accept page where to go.**

- *Goal:* the door of 3.4.
- *Look:* `router.go` (`serveSession`, its refusal of a member's browser, `resolveYard`, `yardPath`), `reauth.go`, `member_test.go` (the refusal rows), `ready.go` (the accept page).
- *Done when:* an active member's browser of a hosted yard gets the four requests of 3.4 and `GET /assets/<file>`, with its own email in the token, in the `/y/<name>/` form and the root form. Every other request answers "the web view is the owner's alone", and each row 3.4 lists is tested, with a real bead's id. An invited member, a removed one and another yard's reach nothing, and a connected yard's web is still the owner's alone. The accept page links to the yard's pairing page.
- *Lines:* product +100, tests +330, docs +30. *Depends on:* 7, so the door opens onto pages made for it.

**10. yardr-hosted: Prove the invite road by hand on a real hosted stack.**

- *Goal:* try on a real stack what this design could only try on stand-ins, and mark the hosted road verified or say what failed.
- *Look:* `router/account-flow-proof` (`drive_invitation` runs a real Kratos, the mail catcher and the provisioner) and `router/push-flow-proof` (runs a real yardr through `YARDR_BIN`).
- *Done when,* with the run's output on the note and what it did not cover:
  - a real yard reports an invite and the catcher holds the mail (none for a verified address); the invitee accepts and `member/state` reads `active`;
  - the invitee signs in, files the card on the yard's pairing page, approves under a fresh sign-in, and the QR's sealed redemption through the router with their session pairs, while another account's session is refused;
  - the operator approves a pairing card in the hosted web, and from a sealed device of the operator's, where the router's capture of that call holds no code;
  - a typed plain code is tried on each backend and what the edge does is written down;
  - a member's browser, with a real bead and an ask of the operator's on the yard, gets the four requests and the static files and is refused that bead's page, its ask page and `/events`.
- *Lines:* shell about +400, docs +30. *Depends on:* 1, 2, 3, 4, 5, 7 and 9.

**11. footplate: Pair a teammate's first device from their row.**

- *Goal:* 3.1 step 6 on desktop.
- *Look:* `src/window/asks.rs`, and the QR sitting built for footplate-nd6a.
- *Done when:* Pair a device on an accepted or unknown row with no device files a pairing card to the operator and opens it; approving draws the existing QR sitting with an End the operator can use; each is tested against a fake yard; a shot is on the note.
- *Lines:* about +120 product, +160 tests. *Depends on:* 6 and 10.

**12. yardr: Open a pairing from a row of the web's People page, and say on the invite card where a new member pairs.**

- *Goal:* the web's **Pair a device** button, and the card's last sentence and the docs that wait for the proof.
- *Look:* the People page of bead 8, `approve.go`, `internal/store/runask_teammate.go` (the card's last sentence), docs/users.md, docs/edge.md.
- *Done when:* on a hosted yard, Pair a device on an accepted or unknown row with no device files a pairing card to the operator and lands on its bead page, where the existing approval draws the QR. The invite card's last sentence says a member of a hosted yard asks for their first device on its pairing page and reaches nothing else of its web, and docs/users.md and docs/edge.md say so.
- *Lines:* `internal/web` about +60 product, +100 tests, docs +30; no net lines in `internal/store`. *Depends on:* 8 and 10.

**13. yardr-hosted: Take the dead member pairing door out of the edge.**

- *Goal:* 3.7 at the edge.
- *Look:* `router/pairing.go`, `router.go` (`memberPairingLocks`, the opener branch of `giftedPairing`), `provisioner/member.go` (`MemberOpen`, `MemberSpend`), `page.go`, `pairing_test.go`, the README.
- *Done when:* `/user/pairing` is an unknown path (404), the lapsed-code text links no yard page, the owner's pairing and the gift check of a code the edge opened stay, tested, and the README says a connected yard older than v0.17.0 pairs its members by the card or at the terminal.
- *Lines:* about -750 product, -1,400 and +60 tests, docs ±40. *Depends on:* 10, passed.

**14. footplate-android and 15. footplate-ios: Teammates, invite and pair a device.**

- *Goal:* two beads, one shape: the list, the form with the preview's sentences, and Pair opening the card the app already draws.
- *Look:* `model/DecisionModel.kt`, `model/PairingSitting.kt` and `api/` on Android; `Model/DecisionModel.swift`, `Model/PairingSitting.swift` and `API/YardClient.swift` on iOS, where `DevicePairCloseSelf` is the pattern of a user call.
- *Lines:* about +450 product and +350 tests each. *Depends on:* 6 and 11, and each is shaped from desktop's.

**Core packages.** `internal/store` about +160 (115 in bead 3, 35 in bead 5, 10 if question 5 is (b)) and `internal/rpc` +8. Both stood at their ceilings on 9 December (104,550 and 8,105, no room), so each raise comes from the week's allowance when the bead is shaped (`docs/contracts/core.md`). `internal/server` +90 (room 591). `internal/web`, `internal/edgelink` and `internal/cli` have no ceiling. None of `dispatch`, `runner`, `hooks`, `yards` or `notify` changes.

**Deploying.** The edge and the yard deploy apart, so each side tolerates the other's absence. An old edge gives the yard `unknown` and a silent mail field. An old yard ignores `mail` and never asks for `state`. A member who reaches a yard whose pairing page is still the notice reads it and asks the operator. The yard's pairing pages (bead 7) land before the edge's door (bead 9), so the door opens onto pages made for it: until then an operator may reach them and a member may not. The card's last sentence changes in bead 12, after the door is live and proven.
