# Echo Deploy & Release

## Release Pipeline

- Echo release binaries built via make release upload to GitHub Releases [source: agent://mbp/dsh/s113; added: 2026-01-15]
- Echo release binaries built via signed tags never local make release [source: agent://mbp/dsh/s213; added: 2026-10-18; verified: 2026-12-02; kind: procedural; status: verified]
  Cross-check git push sync rules in [[notes/cobalt-sync-engine]] before tagging
- npm publish in this environment fails with ENEEDAUTH unless --registry=https://registry.npmjs.org is passed explicitly because default registry points to a mirror [source: agent://mbp/dsh/s214; added: 2026-10-20; kind: procedural; status: verified]
