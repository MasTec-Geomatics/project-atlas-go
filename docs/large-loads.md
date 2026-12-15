# Large reference loads

The [source inventory](source-inventory.md) records a USGS 3DHP archive of 21,912,902,433 bytes (20.41 GiB). The local 16 GiB artifact ceiling deliberately rejects that size. A size measurement does not establish the cause of any historical Wetlands failure.

## Before submitting a national load

1. Check the provider release, permitted use, declared download size, ZIP member count and total expanded size. Recheck on release changes. Use an isolated rehearsal to measure transformation output, time and database growth. Keep the load blocked if the required capacity or completeness is unknown.
2. Budget space on each filesystem separately. During download, the artifact directory holds one pending file per distinct active transfer plus retained and pinned content. A successful write links the file by digest without making a second copy. In the work directory, allow for **all** expanded members or a local copy of a nonarchive input, plus transformed output per concurrent consumer. Even a shared download may have several simultaneous work directories. Include extra room for GDAL scratch files, concurrent inspections, database staging, indexes, WAL and filesystem overhead. Local Compose mounts the artifact volume separately from the default work directory.
3. In **Reference Sources**, mark the source **Heavy** before submission. One Heavy input makes that entire load count against the Heavy limit. Start with one Heavy slot. Light loads can still consume disk and provider capacity. Heavy changes admission only. It cannot raise a byte limit or extend a deadline.
4. Set any justified overrides in Doppler consistently across workers. Drain active work and recreate the workers as described in [local configuration](../deploy/local/README.md#reference-load-limits-and-progress). Begin with a single state and check the outcome before submitting a batch.

| Worker setting | Local example | Scope |
| --- | ---: | --- |
| `ATLAS_MAX_ARTIFACT_BYTES` | 17,179,869,184 | One downloaded artifact. A 3DHP release of the recorded size requires at least 21,912,902,433 bytes here. |
| `ATLAS_MAX_EXTRACT_BYTES` | 34,359,738,368 | Sum of expanded ZIP members. The worker also caps archives at 10,000 entries. |
| `ATLAS_MAX_TRANSFORM_BYTES` | 17,179,869,184 | Transformed feature output per input. |
| `ATLAS_ARTIFACT_CACHE_BYTES` | 68,719,476,736 | Soft retention target. Live leases and recovery checkpoints can prevent eviction. |
| `ATLAS_LOAD_TIMEOUT_SECONDS` | 21,600 | Deadline per River attempt, configurable from 1 to 86,400 seconds. Allow time for waits, retries, verification, transformation and publication. |
| `ATLAS_MAX_HEAVY_LOADS` | 1 | Shared Heavy admission limit within total and host limits. |

Python `f9ecbeff` sets a 60-second per-read timeout and a six-hour load deadline. Go keeps the six-hour default and bounds each load HTTP request to two hours including body transfer. Increasing the load deadline alone cannot make a slower single transfer succeed. The recorded archive would require over 3.04 MB/s sustained before overhead to finish one request. Budget for full retries because partial transfers cannot resume.

## Controlled qualification

The local rehearsal streamed a single stored ZIP member over loopback into the Go artifact store, reopened it with SHA-256 verification and extracted it with the normal ZIP reader and CRC check. The test used a repeated 1 MiB random block and a test-only artifact limit equal to the response length. Allocated bytes were measured from file blocks after syncing both files on Linux. These figures exclude GDAL and PostGIS.

| Fixture | Artifact bytes | Expanded bytes | Concurrent allocated bytes |
| --- | ---: | ---: | ---: |
| ZIP pilot | 67,108,864 | 67,108,728 | 134,217,728 |
| ZIP64 at recorded 3DHP length | 21,912,902,433 | 21,912,902,193 | 43,825,807,360 |

The ZIP64 rehearsal took 113.3 seconds through acquisition, 167.8 seconds through checksum verification and 262.8 seconds through extraction, including syncing the output, within an eight-minute test deadline. These local observations are a one-off capacity check and cannot predict provider speed. The fixture contains no provider features. A live USGS download, actual compression ratio, GDAL transformation and state publication remain release checks.

Routine regressions run in `just verify`. `TestNationalArchiveLimitBeforeTransfer` rejects an excessive declared length before reading the body. `TestUnknownLengthArchiveLimit` confirms an unknown-length response stops at the limit plus one detection byte and leaves no pending file. Both report `artifact_too_large` without an HTTP retry. `TestStalledDownloadHonorsCancellationAndDeadline` verifies deadline and cancellation cleanup. `TestZipProgressCountsWrittenBytesAcrossMembers` covers expansion accounting and cancellation. Investigate `archive_limit`, `transform_limit`, `storage_full` and `deadline_expiration` at their respective stages before retrying.
