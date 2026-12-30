# BBI CRM Agent app icon and link preview

The C-shaped speech bubble is the app mark. Its red tile and gold spark match the colors of the sign-in scene. The original BBI company mark remains available in `logo/bbi-logo.png` and at `/bbi-logo.ico`.

## App icons

- `icons/icon-192.png` is used by the sign-in header, sidebar and app manifest. It and `icons/icon-512.png` have transparent corners.
- `icons/icon-maskable-512.png` has an opaque background and extra space for launcher masks. The iOS icon, `icons/apple-touch-icon.png`, is an opaque 180 × 180 square.
- Browser icons include `icons/favicon.ico`, the 16 and 32 px PNGs and the 64 px fallback at `/favicon.png`.

## Channel logos

`messenger-logo.svg`, `shopee-logo.svg`, `instagram-logo.webp` and `tiktok-logo.png` (128 px) come from [vnlogos](https://github.com/RinNguyens/vnlogos). They are trademarks of their owners and only show which app a chat or channel is on.

## Browser vendor logos

`steel-logo.svg` and `cloudflare-logo.svg` (for Kitesurf) mark the vendors in the browser settings. They are trademarks of their owners and only show where a browser runs. vnlogos has neither, so the Cloudflare cloud is drawn as a single SVG path.

## Link preview

`social/bbi-social-preview.png` is shared by Open Graph and Twitter Card. The generated illustration uses the sign-in scene as its reference. The logo, app name and Vietnamese sign-in line were placed separately using the app's Google Sans font for the text. Keep them inside the center 630 × 630 area of the 1200 × 630 image so they remain visible in a square crop.

When replacing an asset, bump its `?v=` cache key in every reference. Check `frontend/index.html`, both Vue layouts and `site.webmanifest`. The server fills in `__BBI_APP_ORIGIN__` so link previews receive an absolute image URL.
