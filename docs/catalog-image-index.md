# Catalog image index

The production collection is `catalog_images_v1`. The indexing command reads the selected tenant's ERP cache with read-only MySQL transactions. It uses one catalog photo per colorway and product scope, excluding ERP `_DK` stock copies. The encoder runs on the app's private loopback endpoint. Astra receives the image vector and catalog identifiers with the display name and category. Photo URLs, image bytes, messages and stock quantities stay out of the index.

Use the **Manage catalog image index** GitHub workflow on the deployed revision. Run `inspect` to count eligible catalog photos, then `sync` to index them. `verify` checks a reference photo against Astra using its base64-encoded JSON vector and the expected catalog parent code. `enable` repeats the check and requires a complete sync before it applies the tenant settings to both Zalo modes. `disable` removes those settings for the active tenant.

For direct maintenance from the Compose directory, use the tenant slug or its exact ID.

```sh
docker compose exec -T app /app/catalog-image-sync --tenant-slug bbi
docker compose exec -T app /app/catalog-image-sync --tenant-slug bbi --apply
docker compose exec -T app /app/catalog-image-sync --tenant-slug bbi --verify
```

A limited apply can prefill one catalog line using `--parent-code` and `--limit`. An apply resumes from unchanged documents after interruption. Its JSON report counts source images, unchanged documents, writes, remaining sources, stale documents, removals and failed downloads or images. Check the failed and remaining counts before activating lookup. A runtime error ends the command with a nonzero exit code.

Run a regular apply after the ERP cache refresh. Add `--prune` to remove documents whose photos or products were removed from the source. Pruning checks the raw and filtered catalog counts, reloads the snapshot after the upserts, and only deletes stale documents owned by the command for the selected tenant. It skips deletion when an image fetch failed during the run. Use `--refresh` when the catalog changes photo content behind stable URLs.
