# Security

## Report a problem

Please report it privately, not in an issue or a pull request:
[report a vulnerability](https://github.com/K0I05/signalsmesh/security/advisories/new). Say what an attacker
could do, which version you looked at and how to see it happen. If that page does not open for you, open an
issue that only asks for a private contact, without any details.

We aim to answer within a week, and to fix what lets someone in, or reach what is not theirs, before
anything else. You are named in the notes of the fix if you like. Please give us time to release it before
you write about it, and only test on systems and data of your own.

## Which versions get fixes

The newest release and `main`.

## Check a release image

Images are signed by the workflow that built them, starting with the first release after this page was
written. With [cosign](https://docs.sigstore.dev/):

```sh
cosign verify ghcr.io/k0i05/signalsmesh:<version> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github.com/K0I05/signalsmesh/\.github/workflows/image\.yml@refs/tags/v'
docker buildx imagetools inspect ghcr.io/k0i05/signalsmesh:<version> --format '{{ json .SBOM }}'   # what is in it
```

## Run it safely

See [Running it safely](README.md#running-it-safely) in the README.
