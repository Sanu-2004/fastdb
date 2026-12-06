# Third-party licenses

FastDB's dependency versions and checksums are recorded in [go.mod](../go.mod),
[go.sum](../go.sum), and the [Studio lockfile](../studio/package-lock.json).
The [Dockerfile](../Dockerfile) pins container base images and shows which
packages are installed for build, test, and runtime.

| Component | Use | License and notice location |
| --- | --- | --- |
| `github.com/santhosh-tekuri/jsonschema/v6` v6.0.3 | Server schema validation | Apache-2.0, module `LICENSE` |
| `go.yaml.in/yaml/v4` v4.0.0 | Server YAML configuration | Apache-2.0, module `LICENSE` and `NOTICE` |
| `golang.org/x/text` v0.14.0 | Indirect Go dependency | BSD-3-Clause, module `LICENSE` and `PATENTS` |
| React 19.3.1, React DOM 19.3.1, and Scheduler 0.28.0 | Studio runtime bundle | MIT, `LICENSE` in each installed package |
| Vite 8.4.1 | Studio build | MIT, `node_modules/vite/LICENSE.md` |
| TypeScript 5.9.3 | Studio type checking | Apache-2.0, `node_modules/typescript/LICENSE.txt` |
| Playwright Test 1.65.2 | Studio browser tests | Apache-2.0, `node_modules/@playwright/test/LICENSE` |
| ESLint 9.39.1 and typescript-eslint parser 8.50.1 | Studio source lint | MIT, `LICENSE` in each installed package |
| LZ4 and Zstandard | Optional native compression | Debian package-specific notices for `liblz4` and `libzstd` |

Use `go list -m -json all` to locate downloaded Go modules and look up
`LICENSE`, `NOTICE`, and `PATENTS` in their module directories. Use the
Studio lockfile and the files installed by `npm ci` for the complete
JavaScript dependency graph. For system components, use the exact package
versions from the selected artifact. Debian package copyright files are
under `/usr/share/doc/<package>/copyright` in the build and runtime images
where the packages are installed. The Debian LZ4 and Zstandard packages
contain multiple licenses and identify the covered files in their notices.

The default codec-disabled [release candidates](RELEASE_WORKFLOW.md)
bundle the notices for Go and included Studio runtime packages. FastDB's
own license remains an owner decision, tracked as B002 in the
[implementation ledger](../PROGRESS.md#6-architecture-decisions-and-blockers).
