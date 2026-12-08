# Eval privacy for heldout scenarios, and public Go benchmarks as a source (T238)

Research only, no code change. Written 2026-12-08 against main at 13e09a8. "Verified"
means read in OpenRouter's docs or seen in a live response from its public endpoints
(no API key, no model call). "Unverified" is marked where it applies.

## Part 1. Keeping heldout prompts away from providers that retain or train

### What OpenRouter offers

| Control | Where | Effect | Status |
| --- | --- | --- | --- |
| `provider.data_collection` = `"deny"` (default `"allow"`) | per request | only providers that do not collect user data (no non-transient storage, no training) | verified, [provider selection](https://openrouter.ai/docs/guides/routing/provider-selection) |
| `provider.zdr` = `true` | per request | only Zero Data Retention endpoints; an OR with the account and guardrail ZDR settings, so a request can turn it on, never off | verified, [ZDR](https://openrouter.ai/docs/guides/features/zdr) |
| Privacy settings, "training on prompts" | account, [settings/privacy](https://openrouter.ai/settings/privacy) | separate toggles for paid and free models; off means no routing to providers that train | verified, [logging](https://openrouter.ai/docs/guides/privacy/logging) |
| Account ZDR, per model group | account | five groups (Anthropic, OpenAI, Google, SpaceXSI, other); restricts all requests of the group to ZDR endpoints | verified, ZDR page |
| Guardrails (`enforce_zdr_*` fields) | account API | stricter than the account only, never looser | verified, ZDR page |
| Safety Retention choice | account, guardrail | ZDR requests may also use endpoints that keep data "only to prevent abuse"; self-serve default is allow | verified, logging and ZDR pages |
| `only` / `ignore` / `order` + `allow_fallbacks:false` | per request | pin provider slugs by hand | verified; heavier than needed |

Facts that limit any guarantee:
- Safety Retention endpoints are inside the ZDR list: 158 of 1038 endpoints carry `safety_retention:true` (live `GET /api/v1/endpoints/zdr`, 2026-12-08). A per-request `zdr:true` does not exclude them; only the account or guardrail setting does. I found no per-request switch.
- The privacy toggle "has no bearing on OpenRouter's own policies" for prompts it logs itself (logging page).
- In-memory prompt caching is not counted as retention. From 2026-10-27 CSAM screening applies even to ZDR traffic (ZDR page).
- If a provider's policy is unclear OpenRouter assumes it retains and trains (ZDR page). The Data Policy tags are "not a definitive source" (provider selection page).
- Whether a request `data_collection:"deny"` can loosen the account setting: the official page does not say. Third-party writeups say a request can only add restrictions. Unverified in official docs.

### When nothing qualifies

| Source | Status | Code | Message |
| --- | --- | --- | --- |
| [Errors page](https://openrouter.ai/docs/api/reference/errors-and-debugging) | verified text | 503 | "no available model provider that meets your routing requirements"; it does not mention data policy |
| Provider selection page | verified text | 404 | only for `only` vs the account allow list |
| Third-party reports ([useagent](https://useagent.org/blog/openrouter-no-endpoints-found-data-policy), [issue #142](https://github.com/contract-opf/contract-toaster/issues/142)) | secondary, not reproduced (no key) | 404 | "No endpoints found matching your data policy (Zero data retention)"; body has `metadata.failed_routing_step` and `ineligibility_reasons` |

So the code is 404 in practice and 503 in the docs; treat both as "refused by policy". Today `internal/llm/openai/errors.go` `kindOf` already maps 404 and a 400 "No endpoints found" to `KindModelUnavailable`, which moves on to the next fallback. With the field on every request the fallback is also constrained, so this is safe; it would only be wrong if a fallback request omitted the field.

### Does the models API tell us in advance?

| Endpoint | Data policy field? | Status |
| --- | --- | --- |
| `GET /api/v1/models` (our `~/.cache/torno/models.json`, 434 models) | no: keys are `id, pricing, top_provider{context_length,max_completion_tokens,is_moderated}, supported_parameters, ...` | verified on the cache |
| `GET /api/v1/models/{id}/endpoints` | no `training`, `retains`, `data_collection` or `zdr` field; has `provider_name`, `tag`, `quantization`, `pricing`, uptime | verified in the [schema](https://openrouter.ai/docs/api/api-reference/endpoints/list-endpoints) and in 7 live responses |
| `GET /api/v1/endpoints/zdr` | yes, by membership: one row per ZDR endpoint (`model_id`, `tag`, `provider_name`, `safety_retention`, pricing, uptime); public, no key; 1038 rows | verified live; the list is in the ZDR docs |
| `GET /api/v1/providers` | only `privacy_policy_url`, `terms_of_service_url`, `headquarters`, `datacenters` | verified live |

Consequence: `data_collection` cannot be evaluated in advance from the API (only on the web Data Policy tag). ZDR can: join `/models/{id}/endpoints` (`tag`) with `/endpoints/zdr`. ZDR is the stricter, listable criterion, so use it as the advance check.

### Which aliases qualify (live data, 2026-12-08)

Counts are endpoints on OpenRouter whose `tag` is in the ZDR list.

| Alias | Slug | ZDR endpoints / all | Qualifies | Note |
| --- | --- | --- | --- | --- |
| `glm-flash` (default) | `z-ai/glm-5.3-flash` | 34 / 40 | yes | cheapest ZDR (Relace) $0.0399 in, below the catalog's first-party $0.15; Z.AI, SiliconFlow, Baidu, KT, Darkbloom are not ZDR |
| `coder` | `deepseek/deepseek-v4.1-flash` | 30 / 33 | yes | cheapest ZDR (Wafer) $0.05 in, same as catalog |
| `explorer` | `minimax/minimax-m3.1-flash` | 11 / 12 | yes, dearer | first-party Minimax ($0.075) is not ZDR; cheapest ZDR $0.131 in (+75%); output price not checked |
| `mimo-flash` | `xiaomi/mimo-v2.6-flash` | 5 / 7 | yes | first-party Xiaomi and Darkbloom not ZDR; ZDR at $0.14 in, same price |
| `sonnet` | `anthropic/claude-sonnet-5.5` | 2 / 5 | yes | only Vertex and Bedrock; Anthropic first-party, Azure, Claude on AWS are not ZDR |
| `gemma-free` | `google/gemma-4-31b-it:free` | 0 / 1 | no | only Google AI Studio |
| `nemotron-free` | `nvidia/nemotron-3.5-super-vl:free` | 0 / 1 | no | only NVIDIA; the config already says NVIDIA logs prompts |
| `gemma-26b-free` | `google/gemma-4-26b-a4b-it:free` | not queried | no (assumed) | same family as gemma-free; unverified |

Not verified: `data_collection:"deny"` per endpoint (no API); the aliases `gemini-3-flash-preview`, `qwen3-coder-next`, `kimi-k3` used in T142 (not in the config example, not queried). The free-chain default `gemma-free -> nemotron-free -> gemma-26b-free` cannot serve heldout at all.

### Where to hook it

| Piece | Proposal |
| --- | --- |
| Request | `internal/llm/openai/wire.go`: add `Provider *providerOptions \`json:"provider,omitempty"\`` to the request struct (next to `Reasoning`), with `ZDR bool \`json:"zdr,omitempty"\`` and `DataCollection string \`json:"data_collection,omitempty"\``. Body gains `"provider":{"zdr":true,"data_collection":"deny"}`. Send both: ZDR is the checkable one, `deny` costs nothing and is only stricter. Never send `allow_fallbacks` or `only`. |
| Carrier | client-level, set once from config, so `llm.Request` and the agent do not change (the agent must not learn about it) |
| Config | `[providers.openrouter] zero_retention = true` (bool, default false). It sits under `providers.*`, which the project layer already may not set (config.go:301), so a repository cannot switch it on or off. Default false because true breaks the free models and raises `explorer`'s price. |
| torno-eval | a heldout scenario is refused before any run, no override flag, when (a) the effective provider has `zero_retention` off, or (b) any model id of the chosen alias chain has no ZDR endpoint in the ZDR list. Exit as a usage error, message names the alias. Dev scenarios are not restricted. |
| ZDR list source | the same step that refreshes `models.json` also caches `endpoints/zdr` next to it. torno-eval reads the cache and refuses if it is missing or older than a day. This avoids a new HTTP client in torno-eval. |

Smaller alternative that needs no list: refuse heldout when `zero_retention` is off or any chain id ends in `:free`. It misses Minimax-style cases only in cost, not in privacy, because the request field itself makes OpenRouter enforce the policy; the list check only gives a clear early error instead of a 404 mid-run.

Classification:
- Contract change (docs/cli-contract.md, "Configuration (stable keys)", plus `config.example.toml`): the new key `zero_retention`; and, if torno-eval's flags and exit codes are documented there, the heldout refusal. Wire JSON to OpenRouter is internal, not in the contract.
- Security, N2: yes. It decides what leaves the machine, and the refusal is the control that protects heldout. Needs the strong review, a test that the JSON body has the field on every request including fallbacks, a test that the project layer cannot set it, and a test that the refusal cannot be bypassed.
- Residual risk the code cannot remove: Safety Retention endpoints (account setting, see questions), OpenRouter's own logging, and the provider-side staleness of the list.

## Part 2. Public Go benchmarks as a scenario source

Context: the note at docs/decisions.md line 371 ("Multi-SWE-bench Go needs Docker and the network, so it is dropped"). This part re-checks that with numbers.

### Facts

| | Multi-SWE-bench | SWE-bench Multilingual |
| --- | --- | --- |
| License | dataset CC0, "subject to any IP rights owned by Bytedance"; source repos keep theirs; harness Apache-2.0 (verified, [HF card](https://huggingface.co/datasets/ByteDance-Seed/Multi-SWE-bench)) | dataset MIT (verified, [HF card](https://huggingface.co/datasets/SWE-bench/SWE-bench_Multilingual)); source repos keep theirs |
| Go instances | 428: cli/cli 397, grpc-go 16, go-zero 15 (verified, paper Table 2, [arXiv 2504.02605](https://arxiv.org/abs/2504.02605)); mini subset 50 | 42: caddy 14, prometheus 8, gin 8, hugo 7, terraform 5 (verified, [swebench.com](https://www.swebench.com/multilingual.html)) |
| Repo size (paper, files / LoC) | cli/cli 737 / 165k; grpc-go 981 / 261k; go-zero 960 / 118k | not stated; caddy, hugo, prometheus, terraform are all large (unverified) |
| Public since | paper 2025-04-03; collection updated 2025-07-16 (verified) | SWE-smith paper, spring 2025; latest instance 2025-03-12 (verified from the card); release date unverified |
| Offline | built as one Docker image per PR from CI files, with network (paper section 3, verified). Tests run in Docker. | prebuilt images on Docker Hub, `swebench` namespace (verified). Tests run in Docker. |
| Our offline model | no Docker. Needs `go mod download` per base commit into a pre-filled `GOMODCACHE`, then `GOPROXY=off GOFLAGS=-mod=mod`, as `eval.go:669` already sets. Vendoring: unverified for all 8 repos. Test needs of cli/cli (git, network): unverified. | same; terraform and prometheus have heavy test setups (unverified) |
| Storage | `eval/tasks/<name>/repo/` is committed to git. 100k+ LoC snapshots do not fit; each scenario would need a pinned-commit fetch step, which needs network at setup time. | same |
| Spec quality (Go, 605 verified instances) | 26 flagged with a serious issue; 15 rated 0 or 1 of 3 on issue clarity (paper Table 3, verified) | 300 tasks hand-curated for non-ambiguous text (verified) |

### Contamination

| Item | Assessment |
| --- | --- |
| Public for | about 20 months at 2026-12-08; every instance is a merged public PR, so anything trained on GitHub after the PR date has seen the fix. The cheap models in the config were released after 2025. |
| Effect | a pass cannot be separated from memory (same reason Exercism is "smoke"). They can serve as dev only, never heldout. |
| Privacy | already public, so sending them to a retaining provider leaks nothing; the zero-retention rule matters only for in-house heldout scenarios. |

### Estimated yield through our calibration filter

The filter is the D-074 pilot: start fails, solution passes, and not 0/3 or 3/3 for both cheap models. All numbers below are my estimates, not measurements.

| Step | Multi-SWE-bench Go | SWE-bench Multilingual Go |
| --- | --- | --- |
| Instances | 428 | 42 |
| Converted to offline, Docker-free (guess 50-70% / 40-60%) | 215-300 | 17-25 |
| Start fails and solution passes under our harness (guess 90%) | 190-270 | 15-23 |
| Discriminates (guess 15-25%: big repos, issue-text prompts, cheap models likely 0/3 on most) | 30-65 | 2-6 |
| Realistic after setup effort | 20-40, almost all cli/cli | 2-5 |

For scale: our own pool has 3 of 30 non-ceiling scenarios today and R4 aims for 20; these sources could in principle supply the missing discriminating tasks, but they cost a Docker-free importer, a module-cache build per instance, and runs on 100k+ LoC repos (more tokens per run than our $0.02; unmeasured).

## Recommendation

1. Privacy: add `[providers.openrouter] zero_retention` (user layer, default false), sent as `provider:{zdr:true,data_collection:"deny"}` on every request of the client, plus the torno-eval heldout refusal described above. Ask Edu to set the account to "ZDR only, no Safety Retention" so the per-request flag has no hole.
2. Heldout runs use `glm-flash`, `coder`, `mimo-flash` or `sonnet` only. `explorer` costs +75% on input under ZDR. The free aliases are refused.
3. Make this an N2 task: one task for config + wire + test, one for the torno-eval rule and the cache of the ZDR list, each with the contract update in the same commit.
4. Public Go benchmarks: do not import now. Keep the "dropped" outcome of that note; the new reason is size and contamination, not only Docker. If Edu wants a probe, take the 50 Go instances of Multi-SWE-bench mini plus the Go instances of SWE-bench Multilingual, import 10 by hand, and see how many survive the pilot before building an importer.
5. Heldout must stay in-house (mutation generator, T230): public tasks are contaminated and cannot be heldout.

## Open questions for Edu

1. Account settings: do you want Safety Retention off (ZDR only) on your OpenRouter account? Without it, `zdr:true` still allows 15% of ZDR endpoints that keep data for abuse screening. Does this account's privacy page already have the training toggles off for paid and free? I cannot see it.
2. Is `explorer` at about +75% input price acceptable for heldout, or should heldout skip it?
3. Is the early refusal worth a cached ZDR list (a second file next to `models.json`), or is the smaller `:free`-only rule enough, letting OpenRouter's 404 stop the rest?
4. Should the refusal also apply to dev runs of code that is private (the in-house mutation scenarios), or only to the heldout split?
5. Should torno itself get a flag for per-run ZDR (a contract change) for real work on private repositories, or stay config-only?
6. The 404-vs-503 code for a data-policy miss is secondary evidence. Worth one live call with a free model and `zdr:true` (a 404 costs nothing) to record it? It needs an API key, so not done here.
