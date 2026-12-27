# AI policy

We adopt the LLM policy from [Python attrs](https://github.com/python-attrs/attrs/blob/main/.github/AI_POLICY.md).

> [!CAUTION]
> **TL;DR:**
> - We take the responsibility for this project very seriously and we expect you
>   to take your responsibility for your contributions seriously, too. This used
>   to be a given, but it changed now that a pull request is just one prompt
>   away.
>
> - Do not poison human interactions with LLM-generated text.
>   Write it yourself, or don't post it at all.
>   Broken English is better than LLM word salad.
>
> - Every contribution has to be backed by a human who unequivocally owns the
>   copyright for all changes. No LLM bots in `Co-authored-by:`s.
>
> - DoS-by-slop leads to a permanent ban.
>
> - Absolutely **no** unsupervised agentic tools like OpenClaw.
>
> - Do **not** trigger bots like Copilot on this repository. GitHub won't let us
>   block Copilot, but it's a great way to tell you didn't read this.
>
> ---
>
> By submitting a pull request, you certify that:
>
> - You are the author of the contribution or have the legal right to submit it.
>
> - You either hold the copyright to the changes or have explicit legal
>   authorization to contribute them under this project's license.
>
> - You understand the code.
>
> - You accept full responsibility for it.

# New features

New features should be discussed. Open an issue before trying anything major.
New features are not free to maintain and put a burden on the maintainers of the
project, notably when it comes to fixing bugs and when they interfere with future
evolutions. Usage of LLMs exacerbate this point.

# User friendliness

Network people are usually less savvy when it comes to complex systems. There
are three pillars that *Akvorado* follows to make it easier for its target
users:

- `docker compose` to get started quickly for most setups
- easy upgrades through automatic migrations (database and configuration)
- documentation including configuration, exploitation, and troubleshooting

# Style guide

Go formatter takes care of most issues. For the remaining points:

- comments are sentences and should be capitalized
- on the other hand, log messages are not and should *not* be capitalized
- metrics should be named using [Prometheus conventions][]

[prometheus conventions]: https://prometheus.io/docs/practices/naming/

Git commits are prefixed with the component and sub-component of the feature:
`orchestrator/clickhouse: add some feature`. Meta-component are also possible,
like `docs`, `build`, or `docker`.

# Unit testing

We do not aim for 100% code coverage, however most code should be covered by
tests. This is a big task, but it pays when adding new features or refactoring.
The test suite should run quick enough to not become a burden.

Use `make test-go` to run Go tests. You can restrict it to a specific package
with `make test-go PKG=akvorado/orchestrator/clickhouse`. Using just `go test`
would work, but `make test-go` also runs linting and formatting automatically.

If possible, tests should not rely on external components, but when it becomes
hard to do so, it is possible to spawn services through Docker. Locally, one
can spawn them through `docker compose -f docker/docker-compose-dev.yml`:

- `... up clickhouse` to spawn a single ClickHouse
- `... up clickhouse-\*` to spawn a ClickHouse cluster
- `... up kafka` to spawn a Kafka broker

# Hacking

For manual tests, you can use `make docker-dev` to build a Docker container,
then use `docker compose --profile demo up` to run Docker Compose. Each time you
modify the code, repeat this step:

```console
$ make docker-dev && docker compose --profile demo up --wait

```
Alternatively, if you are only working on the console:

```console
$ make docker-dev && CONSOLE_HEALTHCHECK_DISABLED=true docker compose --profile demo up akvorado-console --wait --no-deps
```

Once done, run `docker compose --profile demo down` to stop all the containers.

If you need to work on the frontend part, you can spawn the Docker compose
setup, then in `console/frontend`, use `pnpm run dev` and point your browser to
`http://localhost:5173` instead of `http://localhost:8080`. Any change of
frontend-related files should be applied immediately.

When working on the frontend only, you can skip the local setup entirely and use
a public instance as the API backend. Set `AKVORADO_API_URL` before starting the
development server:

```console
$ cd console/frontend
$ AKVORADO_API_URL=https://demo.akvorado.net pnpm run dev
```

Then, point your browser to `http://localhost:5173`. All `/api` requests are
proxied to the public instance, which provides real data to work with.

# Licensing

The code is licensed under AGPL-3.0-only. When creating new files, be sure to
add the appropriate SPDX header, like for existing files. Feel free to assign
the copyright to yourself or your organization: we do not do copyright
assignment as GitHub terms and conditions already [include][] this:

> Whenever you add Content to a repository containing notice of a license, you
> license that Content under the same terms, and you agree that you have the
> right to license that Content under those terms.

[include]: https://docs.github.com/en/site-policy/github-terms/github-terms-of-service#6-contributions-under-repository-license
