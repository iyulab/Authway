# Settings of an installation

**Question:** how does a company that installed Authway decide by itself where its
mail goes out and how its people get in, and who may decide it?
**Level:** L3 · **Status:** built in Authway.NET · **Source:** this page; the
screen is the mock-up `dev-docs/installation-settings.html` (open it in a browser)

An installation of Authway.NET is set up once by whoever installs it and is then
run by the company. Were everything about it set on the server, a company that
changes its mail password would need the installer. What a company decides for
itself belongs on a page; what the server needs in order to run stays on the
server.

| On the page | On the server only |
|---|---|
| The organization's name | The database, the address of the installation, the keys |
| Mail: which server, which sender, or none | A mail connection the installer provides |
| How new people get in, and the company's domains | What an application is allowed to do |
| Who the administrators are | The first administrator |

The page is offered by Authway.NET alone and announced in
`GET /api/v1/capabilities`. In the central edition the same things are settings of a
tenant, and the console changes them.

## Who may use it

```mermaid
flowchart LR
  server(["Whoever holds the server"]) -->|"names the first, once"| admin
  admin["Administrator<br/>settings · recovery links · people"] -->|"names, removes"| admin
  admin -->|"names, removes"| manager["People manager<br/>people only"]
  manager -->|"names, removes"| manager
  manager -. "cannot change" .-> admin
```

An **administrator** is an ordinary account with a mark of its own, apart from the
mark of a [people manager](people-page.md). The two are separate because they
reach differently far: whoever decides where mail goes out can read a password
reset on its way, and so can reach every account. Looking after people is work a
company hands to several; this is not.

- An administrator has what a people manager has, without carrying that mark.
- The last active administrator stays: suspending, deleting or unmarking them is
  refused. Changes that race for the last one are serialized.
- An account a program operates cannot carry the mark.
- A people manager cannot suspend, delete, unmark, or send anything to an
  administrator's account. Otherwise the smaller mark would reach the larger one.
- The first administrator, and one more when none can sign in, is named on the
  server. Someone who holds the server already holds the database.

## Mail

One of three, and the sign-in screens follow it at once:

1. **The one connected at installation** — what the installer set on the server,
   shown by its sender address alone. Offered only where there is one. Any
   relay that speaks SMTP can stand here.
2. **Our own mail server** — SMTP host, port, encryption, user, password, sender.
3. **None.** Invitations are handed over as links, and nobody signs up by
   themselves, because an address cannot be proved.

What the page chose wins over the server's setting, until it chooses the first
again.

- **Saving is sending.** A test message goes to the administrator who saves, at
  the address of their own account, never to one they type. When the server does not take it, nothing changes and the earlier connection
  stays in use.
- **A stored password is never shown**, and is stored encrypted with the
  installation's keys. Changing host, port, user or encryption needs it entered
  again: otherwise whoever reaches the page could have it sent to a server of
  their own.
- **A user name and password entered here are never sent without encryption.**
  Only whoever configures the server can decide otherwise, for a relay on the same
  machine.
- The answer names one of a few reasons: no answer, refused the credentials,
  refused the sender, refused the recipient or the message, offered no encryption,
  no valid certificate. What the
  server said is shown in one line, and only when it greeted as a mail server.
  Tries are limited, so the page is not a way to look around the network.

## How new people get in

The page sets what the sign-up policy already has
([accounts.md](accounts.md), rule 5):

| Choice | `signup_mode` | `signup_approval` |
|---|---|---|
| Invited people only | `closed` | — |
| At once, with a company address | `domains` | `auto` |
| With a company address and a manager's approval | `domains` | `admin` |

The box under the domains is `invite_scope`. Domains where anyone can have an
address are refused. Without mail only the first choice is there, and the page
says why; connecting mail again does not open sign-up by itself.

## A way back without mail

Where no mail is sent, someone who forgot their password has no way back. An
administrator makes a **recovery link** from the person's row on the people page
and hands it over.

- It works once, for 24 hours, and a new one replaces the earlier one.
- It stands on the word of whoever made it, and ends when they are suspended,
  removed or no administrator any more. It also ends when mail is connected.
- Nothing about the account changes until it is opened and finished. Then the
  password, the passkeys and the second factor are removed, every session ends,
  and the person sets the next password. An administrator takes away and never
  sets one (rule 7 of [accounts.md](accounts.md)).
- It does not prove the address, and the account's address counts as unproved
  afterwards: whoever opened the link may not be its owner.
- It is recorded with the administrator's name, and the person sees on their
  account screen that it was made and used.
- Only where no mail is sent, only by an administrator, and not for oneself. A
  people manager cannot make one: it would let them into any account.

## Rules for every change

- The page takes a token of the account screen's client and no other, like the
  people page, and is served on the installation's own host only.
- Mail, administrators and recovery links need a recent sign-in. What was entered
  is kept while the person signs in again: in that tab, for ten minutes, and the
  mail password only when the save that goes on afterwards needs it.
- A save carries the version it was made from. When someone else saved in
  between, it is refused and the current values are shown.
- Every change is in the audit log: who, when, and which settings. A password is
  recorded as changed, without its value.

## The screen is done when

- [ ] In use, just installed, 24 domains with 12 administrators, loading, could
      not load, and a people manager each look as in the mock-up.
- [ ] The choice of the installer's connection is absent where there is none.
- [ ] A refused and a silent mail server each leave the earlier connection in
      use and say so; an accepted one says where the test message went.
- [ ] Changing host, port, user or encryption asks for the password again.
- [ ] Turning mail off asks first, and sign-up closes with its reason shown.
- [ ] A domain such as `gmail.com` is refused by name.
- [ ] The last administrator cannot be removed, and a single one is advised to
      name a second.
- [ ] A recent sign-in is asked for without losing what was entered, and a save
      over someone else's is refused.
- [ ] On the people page a recovery link is offered to administrators only, asks
      first, and is shown once with a button to copy it.
- [ ] Korean and English, by keyboard alone, and at 375 pixels wide.
