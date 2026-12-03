// The workflow sets vector and expectedParent before running this in cqa-app.
const endpoint = new URL(process.env.ASTRA_DB_API_ENDPOINT);
if (endpoint.protocol !== "https:" || endpoint.username || endpoint.password ||
    !endpoint.hostname.endsWith(".apps.astra.datastax.com")) {
  throw new Error("Unexpected Astra DB endpoint");
}
const tenant = process.env.CQA_CATALOG_DIAGNOSTIC_TENANT;
const token = process.env.ASTRA_DB_TOKEN;
const keyspace = process.env.ASTRA_DB_KEYSPACE || "default_keyspace";
if (!tenant || !token || !/^[a-zA-Z0-9_]+$/.test(keyspace)) throw new Error("Catalog configuration missing");
const response = await fetch(new URL(`/api/json/v1/${keyspace}/catalog_images_v1`, endpoint), {
  method: "POST",
  headers: { "Content-Type": "application/json", Token: token },
  body: JSON.stringify({
    find: {
      filter: { tenant_id: tenant },
      sort: { $vector: vector },
      projection: { sku: 1, parent_code: 1, name: 1, category: 1 },
      options: { includeSimilarity: true, limit: 100 },
    },
  }),
  redirect: "error",
  signal: AbortSignal.timeout(15000),
});
if (!response.ok) throw new Error(`Astra returned HTTP ${response.status}`);
const body = await response.json();
const documents = body.data?.documents;
if (body.errors?.length || !Array.isArray(documents)) throw new Error("Astra search failed");
const picks = documents.map((doc, i) => ({
  rank: i + 1, sku: doc.sku, parent: doc.parent_code, name: doc.name, category: doc.category,
  similarity: doc.$similarity,
}));
console.log(JSON.stringify({
  top: picks.slice(0, 12),
  expected: picks.filter((doc) => doc.parent === expectedParent).slice(0, 5),
}));
