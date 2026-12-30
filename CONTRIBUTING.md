# Contributing to SignalsMesh

Thanks for helping build SignalsMesh.

## Sign your commits (DCO)

We use the [Developer Certificate of Origin](https://developercertificate.org/). Add a sign-off line
to every commit (`git commit -s`):

```
Signed-off-by: Your Name <you@example.com>
```

## Clean-room rule

SignalsMesh is an original design. Work only from public documentation, public APIs and observed
behavior of other products. Do not copy code, database schemas, widget definitions, UI assets or
text from ThingsBoard or any other platform, whatever its license. If you have worked on such code,
say so in your pull request so a reviewer can check the change.

## Workflow

1. Open an issue for anything bigger than a small fix.
2. Branch from `main`, keep pull requests focused, and add tests.
3. Bring the documentation up to date in the same pull request: the guide in `docs/` and settings, fields and addresses in the
   README. The help inside the app is made from both; see [Changing these pages](docs/README.md#changing-these-pages).
4. `make test` must pass. The web app must build (`make web`).

## Code style

- Go: `gofmt`, `go vet`, small packages under `internal/`, errors wrapped with context.
- Vue: Composition API with `<script setup lang="ts">`, strict TypeScript.
