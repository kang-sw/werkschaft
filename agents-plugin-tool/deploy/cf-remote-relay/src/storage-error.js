// Never return platform messages: they can contain request or credential data.
export function storageCode(cause) {
  return cause?.code === "quota_exceeded" || /exceeded allowed|quota[_ ]exceeded/i.test(cause?.message ?? "")
    ? "quota_exceeded" : "store_error";
}
export function storageError(cause) {
  const code = storageCode(cause);
  return new Response(JSON.stringify({ error: code }), {
    status: code === "quota_exceeded" ? 429 : 500,
    headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
  });
}
