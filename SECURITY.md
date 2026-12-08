# Security

Report vulnerabilities through [GitHub's private vulnerability reporting](https://github.com/GillMacedo/promvet/security/advisories/new), not in a public issue.

`promvet` only reads and parses Go files. It never builds, runs or downloads the code it checks, and makes no network calls. Please report privately if a crafted Go file or directory could make it do anything else, such as reading files outside the given directories through a symlink or hanging. A wrong or missed finding is a normal bug, unless it makes broken input look clean. If it does, report it privately too. `promvet` is a diagnostic aid and doesn't enforce anything.
