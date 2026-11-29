# Security policy

## Supported versions

Only the latest release gets security fixes. Upgrade to it before reporting,
if you can, and say which version you checked.

## Reporting a vulnerability

Report it privately through GitHub:
https://github.com/pvlltvk/herdr-multiroot/security/advisories/new

Do not open a public issue for it. Include the multiroot version
(`multiroot --version`), the herdr version, your OS, and the steps to
reproduce it. Leave secrets out, such as values from a workspace's `env`.

This includes a release binary whose checksum the install refused (see
[Troubleshooting](docs/troubleshooting.md#the-install-fails-on-a-checksum)).
