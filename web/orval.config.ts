import { defineConfig } from "orval";

export default defineConfig({
  atlas: {
    input: {
      target: "../contracts/openapi.json",
    },
    output: {
      target: "src/api/generated.ts",
      client: "react-query",
      headers: true,
      httpClient: "fetch",
      baseUrl: "",
      override: {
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
