# Teams and audit log

A workspace is shared by its **members**. Each member is an OIDC identity
(`issuer` + `subject`, never an email address) with one of three roles:

| Role | Can |
|---|---|
| `viewer` | read projects, metrics, findings and the reach checklist |
| `maintainer` | also create and edit projects and distributions, API keys, listings and checklist state |
| `owner` | also manage members and invitations, credentials, notification channels, and read the audit log |

Members and invitations are managed in **Team** in the top bar, or through
`/api/v1/members` and `/api/v1/invitations`. The last owner of a workspace
cannot be removed.

## Invitations

An owner who does not know a person's OIDC subject invites them with a link:

1. In **Team**, pick a role and create a link. The optional note (an email,
   a name) is only there to remember who the link is for. It is never used to
   recognize the invitee.
2. Send the link to the person. It is shown once: only its SHA-256 is stored.
3. They open it, sign in with your identity provider, and join with the
   invited role. If they already belong to the workspace they keep their role
   when it is higher than the invited one.

A link works once and expires after 7 days. An owner can revoke a pending
invitation. The token travels in the URL fragment (`/invite#lfi_…`), so it is
not sent to the server by the browser, nor written to any access log or
`Referer` header. Invitations can only be created by signed-in people, not
with API keys, because they can grant ownership.

## Audit log

Every write (members, invitations, API keys, credentials, projects,
distributions, notification channels, checklist state) is recorded with its
actor (`oidc:<issuer>|<subject>`, `apikey:<id>` or `system:worker`). Secrets
and tokens are never recorded. Owners read it in **Audit log** or with:

```sh
curl -H "Authorization: Bearer $TOKEN" \
  "https://liftoss.example.org/api/v1/audit-log?action=member.&limit=50"
```

Filters: `actor`, `action` (exact, or a trailing dot for a family such as
`project.`) and `target`. Results are newest first; pass the response's
`next_cursor` as `cursor` for older entries.
