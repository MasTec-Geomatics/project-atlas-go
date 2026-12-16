package httpapi

//go:generate go tool oapi-codegen -config oapi.yaml ../../../contracts/openapi.json

//go:generate go tool oapi-codegen -generate client -include-tags IAM -package httpapi -o iamclient.gen_test.go ../../../contracts/openapi.json
