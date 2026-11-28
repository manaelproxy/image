# Security Policy

## Supported Versions

The module has not had a release yet. Once it has, security fixes are made on the latest release only, since the module is pre-1.0 and its API may still change between minor versions.

## Reporting a Vulnerability

If you discover a security vulnerability in manael.org/x/image, please do not report it through public GitHub issues.

Instead, please send an email to **contact@manael.org**.

The decoders parse untrusted input, so a panic, a hang, or unbounded memory use caused by a crafted image is a vulnerability and should be reported this way.

We will review your report and respond as quickly as possible. When reporting, please include as much information as possible, such as:

- The version of the module and of Go you are using
- A file or steps that reproduce the vulnerability
- Any potential impact you have identified
