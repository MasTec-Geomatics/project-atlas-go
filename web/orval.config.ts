import { defineConfig } from "orval";

export default defineConfig({
  atlas: {
    input: {
      target: "../contracts/openapi.json",
    },
    output: {
      target: "src/api/generated.ts",
      client: (clients) => ({
        ...clients["react-query"],
        async client(operation, options) {
          const output = await clients["react-query"].client(operation, options, "react-query");
          if (operation.tags.includes("IAM") && operation.verb === "post") {
            // Orval's last header source wins. Shared options must never override a command key.
            const merge = "getHeaders(headers, options?.headers)";
            if (!output.implementation.includes(merge)) {
              throw new Error("Check Orval header precedence for " + operation.operationId);
            }
            output.implementation = output.implementation.replace(
              merge,
              "getHeaders(options?.headers, headers)",
            );
          }
          return output;
        },
      }),
      headers: true,
      httpClient: "fetch",
      baseUrl: "",
      override: {
        // customFetch rejects error statuses with ApiError.
        tags: { IAM: { fetch: { forceSuccessResponse: true } } },
        // Add the JSON default in customFetch so Orval does not flatten repeated header tuples.
        transformer: (operation) => {
          if (operation.body.contentType === "application/json") {
            operation.body.contentType = "";
          }
          return operation;
        },
        mutator: {
          path: "src/api/fetcher.ts",
          name: "customFetch",
        },
      },
    },
    hooks: {
      // Format the client with the project's formatter, the same way PyCharm formats it.
      afterAllFilesWrite: "vp fmt src/api/generated.ts",
    },
  },
});
