# The people page

**Question:** how does the person who looks after a company's people invite,
suspend and remove them, without being given anything else?
**Level:** L3 · **Status:** built · **Source:** this page; the
screen is the mock-up `dev-docs/people-page.html` (open it in a browser)

A tenant that takes people in by invitation needs someone to do it whenever a
person joins or leaves. That someone works at the company, uses its
applications, and does not know what a client or a redirect address is. The
console is not for them: its accounts belong to the console's own tenant, and its
narrowest role still changes how applications sign in.

## Who may use it

A **people manager** is an ordinary account of the tenant with one mark on it.
It is not a console role and gives none: the account signs in as it always did.

- The mark is set by an operator, a console owner of the tenant or the admin
  key, and by another people manager. The first one is set by the administrator.
- An account a program operates cannot carry it, and neither can an account of
  the console's own tenant: those are administered by console membership.
- A suspended manager is not a manager until the suspension is lifted.
- **The last manager stays.** Suspending, deleting or unmarking the only active
  manager is refused (`last_people_manager`), including deleting one's own
  account. Changes that race for the last one are serialized in the tenant. An
  administrator is not bound by this: they can always name another.

An application learns it from the claim `people_manager: true` in the ID token
and user info, present only when it is so, and shows its link accordingly. The
claim is about this page; what the person may do inside the application stays the
application's.

## Where it is

`/people?client_id=…` in the login screens, next to the account screen, so both
editions have the same page. It signs in with the tenant's account client, and
the API takes no other token: an application that holds a person's token cannot
manage people with it. It opens on the deployment's own host only, like the
account screen; a login domain does not serve it.

## What it can do

An installation of Authway.NET also has **administrators**, who may do everything a
people manager may and a little more; they are described in
[installation-settings.md](installation-settings.md). A people manager cannot change
an administrator's account: the row says whose it is and offers nothing. This part
is designed and not built.

Every call is under `/api/v1/people`. The tenant is the caller's own and is never
a parameter; an id of another tenant is not found.

| Act | Rule |
|---|---|
| List | Accounts of people, pending invitations and people who asked for an account in one list: name, address, state, last sign-in. Searched and paged by the server. Accounts programs operate are left out |
| Invite | An address, and an application when the tenant has more than one. The tenant's allowed domains hold. Resend, cancel |
| Approve, refuse | Someone who [asked for an account](sign-up-approval.md). Approving is inviting. The buttons are on the row, as it is what the person came for; refusing asks first |
| Sign out everywhere | Ends the sessions and nothing else, for an account someone else may be signed in to. Asks first and says that whoever knows the password can come back. A manager's own sessions are on the account screen |
| Suspend, lift | Suspending ends the sessions at once |
| Delete | As an administrator's deletion. Needs a recent sign-in |
| Send a password reset | Mails the person. The manager never sees the link |
| Name or remove a manager | Needs a recent sign-in |
| Put a person in a group, take them out | Only where the tenant allows it, off by default; otherwise the page shows a person's [groups](groups.md) and changes none. Putting someone in needs a recent sign-in, and is refused for a group that carries a role of an application ([application-roles.md](application-roles.md)). Making and naming groups stays with an administrator |

Clients, webhooks, tenant settings and audit logs have no route here, so there is
nothing to hide in the screen. Every act is recorded with the manager as the
actor, and is shown to the tenant's administrators in the audit log.

**Without mail** (an installed deployment that sends none), inviting answers with
the link once, and the manager hands it over; the page offers no password reset
there. The account made from such a link keeps its address unproved
(`email_verified: false`): the manager could have opened the link themselves.

## The screen is done when

- [ ] Nobody else yet, loading, could not load, 340 people, and not a manager
      each look as in the mock-up.
- [ ] Inviting, resending, cancelling, signing out everywhere, suspending,
      lifting, deleting, sending a reset, naming and removing a manager each work from the row's menu, and the
      ones that take something away ask first.
- [ ] The last manager's row says why its acts are off.
- [ ] With one application none is asked for; with two one is chosen.
- [ ] A person's groups show under their name; where the tenant allows it, a box
      ticked in the row's Groups window puts them in at once.
- [ ] Without mail the link is shown once, with a button to copy it.
- [ ] An administrator's row offers a people manager nothing, and an administrator
      sees the link to the settings (not built).
- [ ] Korean and English, by keyboard alone, and at 375 pixels wide.
