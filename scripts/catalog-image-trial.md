# Catalog image retrieval trial

Use an isolated tenant and an Astra collection whose name starts with `catalog_images_trial_`. Index public product metadata only. The same CLIP revision and preprocessing must generate both the indexed vectors and query vectors.

## Run the local encoder

Use a Python virtual environment with Torch, Transformers, Pillow 13 and safetensors. The trial used `torch==2.15.0`, `transformers==5.25.1`, `pillow==13.0.0` and `safetensors==0.8.0`. The first invocation downloads the pinned model. Set `HF_HUB_OFFLINE=1` after the weights are cached.

```sh
python scripts/catalog_image_encoder.py --batch catalog-front.jpg catalog-side.jpg
python scripts/catalog_image_encoder.py --serve --port 8765
```

The service accepts raw image bytes at `POST /embed`. The encoder keeps image bytes on the same machine. The Go backend submits the numeric embedding to Astra.

## Connect the trial

- Use `engine.EnsureCatalogImageCollection` with dimension 512 and `engine.UpsertCatalogImage` to index public catalog images. Use a display name that distinguishes colorways within one parent and omits size when the same image covers multiple sizes.
- Set `ASTRA_DB_CATALOG_IMAGE_COLLECTION` and `CATALOG_IMAGE_ENCODER_URL=http://127.0.0.1:8765/embed` on the local backend. Set `CATALOG_IMAGE_TRIAL_TENANT_ID` to the indexed tenant on both the local backend and gateway.
- Redis retains catalog candidates for six hours under the original image message ID, scoped to the tenant, channel, account and conversation. The gateway sends at most four catalog photo references from the bounded recent history. A cached result can be reused from the original message ID after its photo URL expires.

The experiment returns candidate colorways. Catalog similarity alone does not establish a SKU or a stock result. The screenshot crop targets large inset light panels, and the trial still needs evaluation on independent photos and unfamiliar products before deployment.
