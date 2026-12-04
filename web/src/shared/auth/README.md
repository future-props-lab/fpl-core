# Independent application authentication

`@fpl/core-ui/auth` shares the session hook and safe return navigation. Applications inject their authenticated request adapter, identity DTO, permission/cache invalidation and declared entry path; they retain their own Session/AccountAccess/editor providers.

A callback exchanges a one-time code once, including StrictMode replay, then restores only an application or public-shell path. API/foreign/callback return targets fall back to the app entry. New scopes hide old identities immediately; generation guards discard old reads, rejected refreshes and callback navigation. Identity changes invalidate app-owned query caches through a small callback port. Logout flushes/closes the active scoped editor before revoking its cookie; failed revocation re-registers before editing resumes.

The hook does not create Core accounts or application tokens. Core login/bootstrap belong to their explicit standalone browser forms. Installation service approval and each application's user DSH consent remain distinct operations.
