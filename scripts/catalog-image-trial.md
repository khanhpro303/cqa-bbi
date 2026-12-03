# Catalog image retrieval trial

Use an isolated tenant and an Astra collection whose name starts with `catalog_images_trial_`. Index public product metadata only. The same CLIP revision and preprocessing must generate both the indexed vectors and query vectors.

## Run the local encoder

Use a Python virtual environment with Torch, Transformers, Pillow 13 and safetensors. The trial used `torch==2.15.0`, `transformers==5.25.1`, `pillow==13.0.0` and `safetensors==0.8.0`. The first invocation downloads the pinned model. Set `HF_HUB_OFFLINE=1` after the weights are cached.

```sh
python scripts/catalog_image_encoder.py --batch catalog-front.jpg catalog-side.jpg
python scripts/catalog_image_encoder.py --serve --port 8765
```

The service accepts raw image bytes at `POST /embed`. The encoder keeps image bytes on the same machine. The Go backend submits the numeric embedding to Astra.

The screenshot crop targets large inset light panels. For the tenant catalog sync, permission checks and rollout, use the [catalog image index guide](../docs/catalog-image-index.md).
