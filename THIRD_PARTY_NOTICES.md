# Third-Party Notices and Provenance Audit

The project source is licensed under the root MIT `LICENSE`. That license does
not apply to third-party names, services, game assets or separately licensed
dependencies.

## Reference repository audit

The following repositories were reviewed while researching the project. As of
2026-12-26, each repository's GitHub license metadata endpoint returned 404 and
no `LICENSE`/`COPYING` file was present:

- `acheong08/CVE-2026-114015`
- `jaikishantulswani/CVE-2026-114015-Burp-Bridge`
- `reqable/reqable-mcp-server`

Without an explicit redistribution license, the project does not include,
vendor, copy or ship source code, binaries or derivative files from those
repositories. The iOS modules (Windows and Linux) are independent
implementations written for this project and only cite the public
vulnerability behavior and advisories as technical references. Local
reference clones and bundled toolchains are excluded from the public tree.

## Official game resources

No HTML, JavaScript, CSS, images, emoji artwork, feed snapshots, APK framework
resources, copy or other assets from the game or its CDN are distributed in
this repository. The Android proxy forwards the page from the live upstream
site. The configuration builder contains only minimal protocol metadata
(emoji code strings and Unicode aliases), with no official artwork.

## Go runtime

Release binaries and the Android proxy binary are compiled with the Go
toolchain. The Go runtime is distributed under the following license and
patent grant:

```text
Copyright 2009 The Go Authors.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google LLC nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

Go PATENTS file:

```text
Additional IP Rights Grant (Patents)

"This implementation" means the copyrightable works distributed by
Google as part of the Go project.

Google hereby grants to You a perpetual, worldwide, non-exclusive,
no-charge, royalty-free, irrevocable (except as stated in this section)
patent license to make, have made, use, offer to sell, sell, import,
transfer and otherwise run, modify and propagate the contents of this
implementation of Go, where such license applies only to those patent
claims, both currently owned or controlled by Google and acquired in
the future, licensable by Google that are necessarily infringed by this
implementation of Go.  This grant does not include claims that would be
infringed only as a consequence of further modification of this
implementation.  If you or your agent or exclusive licensee institute or
order or agree to the institution of patent litigation against any
entity (including a cross-claim or counterclaim in a lawsuit) alleging
that this implementation of Go or any code incorporated within this
implementation of Go constitutes direct or contributory patent
infringement, or inducement of patent infringement, then any patent
rights granted to you under this License for this implementation of Go
shall terminate as of the date such litigation is filed.
```

No other third-party runtime libraries are bundled by this project. Python
scripts use the standard library only; the configuration builder uses plain
HTML, CSS and JavaScript without external dependencies.
