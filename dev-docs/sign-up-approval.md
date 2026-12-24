# Signing up with an administrator's approval

**Question:** when a tenant lets people ask for an account but wants to look at
each one first, what is kept while they wait, and what does a yes do?
**Level:** L3 · **Status:** built in both editions; the single-tenant
one has no events · **Source:** this page

A tenant says who may sign up (`signup_mode`) and who may be invited
(`invite_scope`). A third setting, `signup_approval`, says whether signing up is
enough: `auto` (the default) or `admin`.

**Approving a request sends an invitation.** An invitation is already the
approval in every other path: it is found by the address, it lets the person in
by whichever way they sign in next, it runs out, and it can be withdrawn. So
nothing else in the system learns of a person who waits.

```mermaid
flowchart TD
  start(["Someone without an account<br/>signs in or signs up"]):::actor
  proof{"Address proved?"}
  invited{"Invitation<br/>in scope?"}
  mode{"signup_mode<br/>lets them?"}
  approval{"signup_approval"}
  account["Account"]:::part
  request[("Sign-up request<br/>address · name · application")]:::store
  look{"Administrator or<br/>people manager"}
  invitation[("Invitation")]:::store
  refused["Nothing is made<br/>and nothing is told"]:::part

  start --> proof -- yes --> invited
  proof -- no --> refused
  invited -- yes --> account
  invited -- no --> mode
  mode -- no --> refused
  mode -- yes --> approval
  approval -- auto --> account
  approval -- admin --> request --> look
  look -- approve --> invitation -- "mailed; the next sign-in" --> account
  look -- refuse --> refused

  classDef actor fill:#fff,stroke:#555
  classDef part fill:#eef,stroke:#447
  classDef store fill:#efe,stroke:#474
```

## A request

- It is made only after the address is proved, so an administrator never judges
  an address somebody else typed, and a stranger cannot fill the list with other
  people's.
- It holds the address, the name the person or their provider gave, the
  application they came from, the language they read (so that the mail that
  approves is in it), and when. No password and no provider account: a
  person who waits has nothing to sign in with, and there is nothing to clean up
  after a refusal.
- One request waits per address. Asking again while it waits changes nothing.
- It runs out after 30 days. A tenant has room for 1,000 that wait; past that a
  new one is not taken, and the administrators are told so.
- A refused address may ask again after 30 days. Until then asking is answered
  the same as ever and makes no request, so a refusal is not a conversation.

## What each side sees

- **The person**, once their address is proved: that the request was passed on
  and that a mail comes if it is approved. Before the proof the answer is the
  same for every address, as everywhere else. A refusal is not mailed.
- **An application** gets `access_denied` with a description that says approval
  is awaited, so that it can show something better than a failure.
- **Administrators and people managers** see requests next to the open
  invitations on the people page and in the console, and approve or refuse each.
  They are mailed that requests wait, at most once a day.
- **The tenant's backend** is told by the webhook event `signup.requested`, and
  may answer with a service credential that may invite.

## Rules

- Approving is inviting, with the same permission, the same audit entry and the
  same mail. It names the request it answers, and replaces an open invitation
  the address already has. Inviting an address that waits answers its request.
- An invitation that answers a request is checked against `signup_mode` when it
  is used, not `invite_scope`: the tenant let the person ask, and a tenant that
  has since closed sign-up lets them in no more.
- A person who asked again after a refusal, or finds no room, reads what everyone
  who waits reads.
- Changing `signup_approval` to `auto` approves nobody who waits. Each request
  is still answered by a person, or runs out.
- Removing an account takes along what would let its address back in: its
  requests, and an invitation that is still open.
- An installation that sends no mail offers no sign-up, and so no approval.
- Where people have only passwords, the link they ask for proves the address and
  asks for a name; the password is chosen from the invitation, after the
  approval. An address there keeps one request, the latest.

## Not taken

- **An account that is waiting.** It would need a state that every sign-in,
  token, search, event and count has to know, in every implementation, and the
  one that forgets it lets the person in.
- **Asking for a password with the request.** It would be kept for people who
  may never be let in.
- **Rules that approve by themselves** (a domain approved, others looked at).
  The mode already says who needs nobody's yes; two lists of the same kind would
  disagree.
