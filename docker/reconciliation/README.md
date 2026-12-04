# Zalo reconciliation deployment profile

This optional Compose overlay gives the `app` container read-only access to the
configured Google Drive root. The feature remains disabled while
`ZALO_RECONCILIATION_MODES` is empty.

## One-time Google setup

1. Enable Google Drive API and Google Sheets API in the deployment's Google
   Cloud project.
2. Create a dedicated service account without broad project roles.
3. Share only the reconciliation root folder with the
   service-account email as Viewer.
4. Store its JSON key outside this repository, for example:
   `/etc/cqa/secrets/zalo-reconciliation-google.json`. Restrict the file to the
   deployment account (mode `0600`).

The application requests read-only Drive and Sheets scopes. It exchanges this
JSON key for short-lived Google OAuth access tokens. The key belongs only on the
backend host and is independent of the Langflow and Zalo credentials.

Check the Drive folder and any customer export for excess file or link access
before activating the feature. Drive exports the entire workbook as PDF. The
exported workbook should contain only material approved for that customer.

## Configure and validate

Copy `reconciliation.env.example` to a protected path outside the repository,
then set `ZALO_RECONCILIATION_TENANT_ID` and the absolute credential path. Keep
`ZALO_RECONCILIATION_MODES` empty for the first deployment.

Render the merged configuration locally before starting containers:

```sh
docker compose \
  --env-file .env \
  --env-file /etc/cqa/reconciliation.env \
  -f docker-compose.yml \
  -f docker-compose.reconciliation.yml \
  config --quiet
```

The read-only source check uses the same Google client and file selection as the
MCP. It reports the period, number of configured numeric cells and PDF size.
It does not save the PDF or call a channel sender.

```sh
set -a
. /etc/cqa/reconciliation.env
set +a
export ZALO_RECONCILIATION_GOOGLE_CREDENTIALS_FILE="$ZALO_RECONCILIATION_GOOGLE_CREDENTIALS_HOST_FILE"
cd backend
go run ./cmd/check-zalo-reconciliation -customer "$CUSTOMER_CODE" -year "$RECONCILIATION_YEAR" -month "$RECONCILIATION_MONTH" -pdf
```

Configure the [skill on the existing Agent](../../langflow/reconciliation-flow.md).
On the first deployment, update both the application and the personal Zalo
gateway for Chatbot and Internbot. The gateway requires the same existing
`PERSONAL_ZALO_GATEWAY_ADMIN_SECRET` as the app. For an OA-only rollout, update
`app`:

```sh
docker compose \
  --env-file .env \
  --env-file /etc/cqa/reconciliation.env \
  -f docker-compose.yml \
  -f docker-compose.reconciliation.yml \
  up -d --build app personal-zalo-gateway
```

After synthetic tests pass, enable only the intended modes. The OA webhook must
use signature enforcement:

```dotenv
ZALO_RECONCILIATION_MODES=zalo_oa,personal_zalo,internbot
```

Setting the modes back to an empty value is the rollback switch; no image
rollback is required.

## Secret boundaries

- `LANGFLOW_API_KEY` is a deployment-level administrator credential. Keep it in
  the main protected `.env` or the deployment secret manager; never expose it
  to a tenant or include it in this profile.
- `ai_agent_erp_token_public` is the tenant-scoped public ERP agent token stored
  in CQA `AppSetting`. Configure it through the existing CQA AI Engine settings;
  it is not a Docker environment variable.
- The service-account JSON is mounted by Compose as
  `/run/secrets/zalo-reconciliation-google.json` and is read-only inside the
  `app` container.
