# Catalog image index

The production collection is `catalog_images_v1`. The indexing command reads the selected tenant's ERP cache with read-only MySQL transactions. It uses one catalog photo per colorway and product scope, excluding ERP `_DK` stock copies. The encoder runs on the app's private loopback endpoint. Astra stores each catalog photo's CLIP vector, optional 24×24 foreground color grid, catalog identifiers, display name and category. Original photo files, URLs, messages and stock quantities stay out of the index.

Use the **Manage catalog image index** GitHub workflow on the deployed revision. Run `inspect` to count eligible catalog photos, then `sync` to index them. `verify` checks a reference photo using its base64-encoded JSON encoder output and the expected catalog parent code. `enable` repeats the check, requires at least 95% index coverage and zero stale entries, and configures the encoder and index for the tenant. `disable` removes those settings for the active tenant.

In **MCP → Công cụ theo bot**, enable **Tìm sản phẩm bằng ảnh** for each bot that should use it. Zalo OA, chatbot Zalo cá nhân and Internbot each have their own switch, off by default. With specialist agents enabled, also select the tool in the corresponding agent's tool list.

The existing ERP MCP server exposes `search_product_by_image` through its Langflow **Toolset → Tools** connection. The tool accepts an `image_ref` shown for a verified turn with product access. A call looks up that photo or reuses its cached match. The bot can use the resulting parent code with `search_product_variants` for the requested included attributes and stock. The result here contains catalog candidates and similarity, while stock comes from ERP.

The application retrieves likely candidates by CLIP similarity. Where a product is separable from a plain background, a compact foreground descriptor can verify the same catalog render. The query descriptor stays within the application. It compares against descriptors from catalog images returned by the index, and a duplicated render across different product lines cannot establish which line the customer meant.

For direct maintenance from the Compose directory, use the tenant slug or its exact ID.

```sh
docker compose exec -T app /app/catalog-image-sync --tenant-slug bbi
docker compose exec -T app /app/catalog-image-sync --tenant-slug bbi --apply
docker compose exec -T app /app/catalog-image-sync --tenant-slug bbi --verify
```

A limited apply can prefill one catalog line using `--parent-code` and `--limit`. An apply resumes from unchanged documents after interruption. Its JSON report counts source images, unchanged documents, writes, remaining sources, stale documents, removals and failed downloads or images. Check the failed and remaining counts before activating lookup. A runtime error ends the command with a nonzero exit code.

Run a regular apply after the ERP cache refresh. Add `--prune` to remove documents whose photos or products were removed from the source. Pruning checks the raw and filtered catalog counts, reloads the snapshot after the upserts, and only deletes stale documents owned by the command for the selected tenant. It skips deletion when an image fetch failed during the run. Use `--refresh` when the catalog changes photo content behind stable URLs.
