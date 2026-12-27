# Accounts and how they sign in

**Question:** what is an account made of, and which rules about how it signs in
always hold?
**Level:** L3 · **Baseline:** `a5a7056` (`apps/central/api/pkg/user`), `0304bae`
(`apps/central/api/pkg/passkey`) · **Source:** this page; behavior is pinned by the
conformance scenarios for accounts, connections and passkeys

An account belongs to exactly one tenant. Its ways to sign in are separate
records, so that adding, removing and checking them are the same operations
whatever the way is.

```mermaid
erDiagram
  TENANT ||--o{ ACCOUNT : "has"
  TENANT ||--o{ CLIENT : "has"
  TENANT ||--o{ INVITATION : "issues"
  ACCOUNT ||--o| PASSWORD : "may have"
  ACCOUNT ||--o{ LINKED_IDENTITY : "signs in with"
  ACCOUNT ||--o{ PASSKEY : "signs in with"
  ACCOUNT ||--o| SECOND_FACTOR : "may have"
  INVITATION }o--o| CLIENT : "may name"

  LINKED_IDENTITY {
    string provider "google, github, microsoft, apple"
    string subject "the provider's own id"
    string email_at_link "address the provider reported"
  }
  PASSKEY {
    bytes credential_id "unique within the tenant"
    string name "chosen by the person"
  }
  SECOND_FACTOR {
    string kind "TOTP, with recovery codes"
  }
```

## Ways to sign in

| Way | Record | Notes |
|---|---|---|
| Password | The account's password hash | May be absent: an account that signs in another way has none |
| Emailed link | None — the account's address | Gated by the tenant's sign-up policy like every other way |
| Provider account | One `LINKED_IDENTITY` per provider account | An account may have several, at one provider and at several |
| Passkey | One `PASSKEY` per registered credential | A discoverable, user-verified credential, bound to the login screen's host |

A second factor, when the account has one, is asked after whichever first factor
was used.

## Rules that always hold

1. **A tenant is a wall.** A provider account, a passkey and an address belong to
   the account in one tenant; the same person in two tenants has two accounts, and
   a credential of one tenant never opens another. A provider account is unique
   within a tenant (tenant, provider, subject); a passkey's credential id is
   unique within a tenant only. The database holds the wall for what hangs on an
   account — linked provider accounts, passkeys, claims, delegations and approval
   requests name their account by tenant and id together, so a row cannot name an
   account of another tenant.
2. **The last way in stays.** Removing a way to sign in is refused when it is the
   account's last one — a password, a provider account or a passkey. Removals that
   race for the last one are serialized, so the check cannot be passed by two
   requests at once.
3. **A link is made only on a verified address.** A provider account links to an
   existing account automatically only when the provider verified the address and
   the account's own address is verified. When only the account's address is
   unproved, the sign-in waits while its mailbox proves it: the login screen has
   a link sent to the account the flow led to, never to an address or an account
   the caller names, and the same sign-in then goes on. An account that already
   has a password is sent a reset rather than a verification, because whoever
   set that password had not proved the address. Whoever used an account before
   its mailbox proved it may be someone else, so nothing of theirs stays: its
   sessions end before the mail goes, and a reset that is the first proof
   removes the passkeys, provider accounts, second factor, unused sign-in tickets
   and delegations added until then. An account that
   signs in with either is not offered the mail. Otherwise the person signs in to
   the account first and adds the provider account from the account screen. A
   suspended account is refused before anything is linked to it.
4. **A token an application holds is not the person.** A way to sign in that the
   account did not have — a first password, a passkey — is added with a token
   issued to the **account screen** and a recent sign-in; another application's
   token is refused, so an application cannot choose a way in for the person.
   Adding a provider account is finished in the person's own browser with their
   own token, so a link forced onto their browser cannot attach anyone's account
   to anyone's.
5. **Who may sign up and who may be invited are two decisions.** Without an
   invitation an account is made for no one, unless the tenant lets in the
   people of its own email domains or anyone (`signup_mode`); who can be invited
   is decided apart from it (`invite_scope`), so a company can take in its own
   people and still invite a partner. A tenant may also look at each person who
   signs up ([approval](sign-up-approval.md)). An invitation is itself the approval.
   Either way the address is proved first. Magic links, provider sign-in and
   passkeys are gated by the same policy and never become a side door, and an
   implementation that has only passwords mails a link that proves the address
   and asks for one. How a tenant takes people in is a fact
   about the tenant, not about any address: the sign-in flow and the answers to
   a request for an emailed link carry it, the same for an address with an account
   and one without, so a screen can tell someone who cannot sign in that the
   service is for invited people without saying who has an account.
6. **Passwords are checked where they are stored.** Every way of setting one —
   accepting an invitation, changing it, resetting it — meets the same rule: the tenant's least length,
   the greatest length the hash reads, and, where the deployment turns it on, a
   check against known data breaches that sends out only five characters of a hash.
7. **What a person has lost, an administrator can take away, not replace.** A
   lost passkey is removed and a lost second factor turned off; nobody but the
   person sets the next one. The account's sessions end first, because whoever
   holds the lost device may be signed in on it, and nothing changes when they
   cannot be ended. As wherever an account's sessions end, a sign-in on its way,
   waiting for a step or not followed yet, ends with them. It takes the admin key or an administrator in the console:
   no service credential, and not the people page, since it removes
   what stands between a stolen first factor and the account.
8. **A change in how an account signs in is told to its owner.** A password
   set, changed or reset, a passkey added or removed, a second factor turned on
   or off, a provider account connected or disconnected: each sends the account's
   address one notice, in the language of the request that made the change. The
   notice names what changed and when, and what to do if the owner did not do it;
   it carries no link and no secret, so it can never be the way into the account.
   The mail an old address gets when the account moves away from it is the one
   exception (changing-the-address.md): its link takes the account back.
   It is sent from the audit record of the change, so it goes out for exactly the
   changes that are recorded as made, and only to an address the account has
   verified, never to a suspended account. One account is sent at most ten an
   hour, and a notice that cannot be sent never blocks the change. A notice
   detects; it does not prevent — what stops a stolen session from adding a way
   in is rule 4.

## What is kept, and for how long

What Authway keeps about a person, what leaves it, and what deleting an account
removes is in `docs/data-facts.md`.
