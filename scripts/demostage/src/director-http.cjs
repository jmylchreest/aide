async function httpChoice(config, input, schema, request) {
  const remote = config.provider === "openai";
  const url = new URL(
    config.endpoint ?? "http://127.0.0.1:19374/v1/chat/completions",
  );
  if (url.username || url.password || url.hash || url.search)
    throw Error("Use a plain endpoint and environment credentials");
  if (
    remote
      ? url.protocol !== "https:"
      : url.protocol !== "http:" ||
        !["127.0.0.1", "[::1]"].includes(url.hostname)
  )
    throw Error("Unexpected Director endpoint");
  const headers = { "Content-Type": "application/json" };
  if (remote && config.apiKeyEnv) {
    const key = process.env[config.apiKeyEnv];
    if (!key) throw Error("Missing API credential");
    headers.Authorization = "Bearer " + key;
  }
  const { instructions, ...fields } = input;
  const text = JSON.stringify(fields);
  const format = { name: "selection", strict: true, schema };
  const body =
    config.api === "responses"
      ? {
          model: config.model,
          instructions,
          input: text,
          store: false,
          text: { format: { type: "json_schema", ...format } },
        }
      : {
          model: config.model,
          ...(remote
            ? {}
            : {
                temperature: 0,
                max_tokens: schema.properties.choice ? 30 : 256,
              }),
          stream: false,
          messages: [
            { role: "system", content: instructions },
            { role: "user", content: text },
          ],
          response_format: { type: "json_schema", json_schema: format },
        };
  const response = await request(url, {
    method: "POST",
    redirect: "error",
    signal: AbortSignal.timeout(config.timeoutMs),
    headers,
    body: JSON.stringify(body),
  });
  if (!response.ok)
    throw Object.assign(Error("Director request failed"), {
      httpStatus: response.status,
    });
  const result = await response.json();
  if (config.api === "responses") {
    if (result.status !== "completed") throw Error("Response incomplete");
    return result.output
      .filter((item) => item.type === "message")
      .flatMap((item) => item.content)
      .filter((item) => item.type === "output_text")
      .map((item) => item.text)
      .join("");
  }
  return result.choices[0].message.content;
}
module.exports = { httpChoice };
