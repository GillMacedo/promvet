# 3. Input that can't be trusted gets no result

Status: accepted, 2026-12-08

A Go file cut off partway can hide the call that panics, and a directory with no client_golang code would otherwise pass as clean. In these cases promvet exits 3 and prints why, with or without `-fail`, and never prints "No problems found": a parse error, a file without a final newline, a name nothing declares, no Go files, no client_golang import, or no metrics. A cut inside a comment or a type name can still parse, which the integration tests found, so the newline and undeclared-name checks were added.
