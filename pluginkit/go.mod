module github.com/QuantumNous/new-api/pluginkit

go 1.26.0

require (
	github.com/MoeForge/moego v0.1.0-alpha.6
	github.com/MoeForge/moejs v0.2.0-alpha.6
	github.com/QuantumNous/new-api/relaykit v0.3.8
	github.com/anknown/ahocorasick v0.0.0-20190904063843-d75dbd5169c0
	github.com/golang-jwt/jwt/v5 v5.3.0
	github.com/google/uuid v1.6.0
	github.com/stretchr/testify v1.12.1
	github.com/tidwall/gjson v1.19.0
	github.com/tidwall/sjson v1.2.5
	golang.org/x/net v0.65.0
)

require (
	github.com/anknown/darts v0.0.0-20151216065714-83ff685239e6 // indirect
	github.com/samber/lo v1.53.0 // indirect
	github.com/tidwall/match v1.1.1 // indirect
	github.com/tidwall/pretty v1.2.1 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/QuantumNous/new-api/relaykit => ../relaykit
