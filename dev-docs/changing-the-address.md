# Changing an account's address

**Question:** how does a person move their account to another email address
without losing it, without someone else taking it that way, and without an
application mistaking them for a new person?
**Level:** L3 · **Status:** the person's change and its undo are built; an
administrator's start and Authway.NET are not · **Baseline:** `386f285`
(`apps/central/api/pkg/user`) · **Source:** this page; accounts.md holds the rules
it relies on

An address is three things at once: the name a person types to sign in, a way in
(an emailed link, a password reset), and what an application shows as the person.
The account itself is its id, `sub`, which a change never touches: passkeys,
provider accounts, the second factor, groups, delegations and claims hang on the
id and stay.

Whoever can move the address can take the account. So a change needs the account
**and** the new mailbox, and the old mailbox can undo it for a while.

```mermaid
stateDiagram-v2
  [*] --> Asked: account screen, recent sign-in
  Asked --> Asked: code mailed to the new address
  Asked --> [*]: 15 minutes pass, or withdrawn
  Asked --> Changed: the person enters the code
  Changed --> Settled: 7 days pass
  Changed --> Undone: the old mailbox confirms
  Undone --> [*]: old address back, sessions over
  Settled --> [*]: old address free again
```

## The change

1. On the account screen the person names the new address. The one the account has
   must be proved: until it is, its mailbox can still claim the account, and
   moving it away would end that. Asking takes the account
   screen's token and a recent sign-in, second factor included, as adding a way
   to sign in does (accounts.md, rule 4).
2. A code goes to the new address. The answer is the same whether or not that
   address has an account in the tenant; when it has one, the mail says so to its
   owner and carries no code. The code has the lifetime and the attempt limit of
   the emailed sign-in code (15 minutes, five tries). An account is sent five
   codes in that time, and so is an address; past that the account is refused, and
   the address is sent nothing more without a word on the screen.
3. The code is typed into the same screen. It is a code and not a link, so that a
   mailbox owner who clicks what they are sent cannot finish someone else's change.
4. In one transaction the account takes the address, verified, and the old one is
   held for it. Uniqueness in the tenant is the database's, so two changes racing
   for one address end with one refused.

Until then the change is kept only in the short-lived store: it belongs to the
session that began it and to the address the account had, and a new one replaces
it. An account made for testing, or one a program operates, has no such change.

With the change:

| What | Becomes |
|---|---|
| Other sessions, and the applications' | End. The next sign-in gives each application the new `email` |
| Links, codes and resets mailed to the old address | Stop working |
| Sign-ins on their way | Start over, as wherever sessions end |
| An open invitation or sign-up request for the new address | Closed: the person is in |
| Linked provider accounts | Stay. They are matched by the provider's id; the address noted at linking is history |
| The second factor and passkeys | Stay |

## The old address

For seven days the old address is **held**: nobody can be invited, sign up, be
created or move to it, and a provider account that reports it neither links nor
makes an account. The account itself goes back by undoing, not by a second change:
that would leave the address in between able to undo the return. This keeps a stranger from appearing under an address
applications have just seen.

It is sent one mail, saying that the account moved and when, with a link to undo.
The undo depends on this mail, so it waits in the database, its token encrypted,
until the mail service has taken it. The mail does not name the new address. Opening
the link changes nothing; the page asks, and confirming:

- puts the old address back and ends every session, before and after;
- removes the password, whenever it was set: whoever moved the account signed in
  to it, and may have done so with the password;
- removes the passkeys, provider accounts, delegations and second factor added
  since the week before the change, because whoever takes an account may give
  themselves a way in before they move it, and the sign-in tickets and approval requests that wait;
- undoes the changes of address made after it;
- mails the old address a password reset.

A request that was let in before the undo and writes after it finds the account
changed and is refused: a password, a passkey, a provider account and a second
factor are each written against the account as it was when the request was
admitted, and a reset only while it is still open.

A second factor older than that is still asked. This is the one notice with
a link in it (accounts.md, rule 8). It gives its reader nothing the mailbox could
not already do the day before: reset the password.

A person who is leaving a mailbox that someone else will read, a former
employer's, needs the change to be final at once. That is what a change an
administrator starts is for.

## An administrator

An administrator can **start** a change, for a person whose address the company
changed or whose old mailbox is gone, and cannot finish one. The person finds it
waiting on the account screen and enters the code sent to the new address. As
both agreed, there is no undo; the old address is told, without a link, and is
free as soon as an administrator releases it.

An administrator who could finish it alone could move any account to a mailbox of
their own and reset its password. That is entering around the person, which
sign-in tickets already refuse. A person who can reach neither their account nor
their old mailbox is therefore outside this design; they are invited again.

An account a program operates has nobody to agree, so an administrator sets its
address directly, unverified as at its creation.

## What the tenant decides

`email_change` in the tenant's settings: `off` (the default) or `on`, for people
starting a change themselves. It is off because an application may still find
people by `email`, and only the tenant knows. An administrator can start a change
either way.

The new address must be one an account could come to exist for: one the tenant
lets sign up, or one that may be invited (`signup_mode`, `invite_scope`,
`allowed_domains`). It is refused by name (`address_not_allowed`), as it is a fact
about the tenant. Approval is not asked again: the person was already let in.

## What applications see

- `sub` is the same; `email` changes and stays `email_verified: true`.
- The event `user.email_changed` names the account and, like every event, not
  the address; the application reads it.
- An application that stored people by `email` takes the person for a new one, and
  after the hold may take someone else for them. The guide for applications says
  to store `sub`; the setting's help text says to check this before turning it on.

## Record and removal

`user.email_changed`, `user.email_change_started` and `user.email_change_undone`
are audited with both addresses. A held address is removed when its time is up,
and with the account: whoever can delete the account can end the undo too, as they
could delete it before there was one.

## Both editions

The contract and conformance scenarios are the same; `capabilities.email_change`
says whether an implementation offers it. An implementation without mail offers
only the administrator's change of an automation account.

## Order of building

1. The person's change and its undo, from the contract to the account screen and
   the undo page, with the held address and the tenant setting.
2. The administrator's start, in the console.
3. Authway.NET.
