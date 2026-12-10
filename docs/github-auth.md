# GitHub sign-in

Oracle reads repositories and pull requests with read-only access (FR-11, NFR-07). It offers three ways to sign in, and stores the resulting token only in the OS keychain (macOS login keychain, or the Secret Service on Linux), under the service `dev.oracle.app`.

| Method | What the user does | Access |
| --- | --- | --- |
| Device flow | Opens the verification URL Oracle shows and types the code | Read-only: the GitHub App's permissions |
| Fine-grained token | Pastes a token with **Contents: read** and **Pull requests: read** | What the token grants |
| GitHub CLI | Nothing, if `gh` is signed in; Oracle runs `gh auth token --hostname HOST` | What `gh`'s token grants (Oracle warns about write scopes) |

Oracle itself only ever sends `GET` requests.

## Registering the GitHub App for the device flow

The device flow needs a client id. Use a GitHub App rather than an OAuth App: an OAuth App can't ask for read-only access to private repositories, while a GitHub App's user token is limited to the app's permissions.

1. GitHub → Settings → Developer settings → GitHub Apps → **New GitHub App**.
2. Name it, set any homepage URL, and turn off the webhook.
3. Under **Identifying and authorizing users**, enable **Device flow**.
4. Repository permissions: **Contents: Read-only**, **Pull requests: Read-only**, **Metadata: Read-only**. Nothing else.
5. Create it, then install it on the accounts or organizations whose repositories Oracle should read.
6. Copy the **Client ID** (it starts with `Iv1.` or `Iv23`) and set it as `ORACLE_GITHUB_CLIENT_ID` for the backend, or in Oracle's settings. A client id is not a secret.

## GitHub Enterprise Server

Set the web URL to `https://HOST` and the API URL to `https://HOST/api/v3`. Register the GitHub App on that server.

## Revoked or expired tokens

On startup and before each walkthrough Oracle validates the stored token (`GET /user`). A `401` shows the sign-in screen again instead of failing later. Signing out deletes the token from the keychain.
