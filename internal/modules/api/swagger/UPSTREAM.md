# Vendored Swagger UI

Swagger UI v5.36.0, upstream commit `d157bfe091710f3a21d4c3be55985293d84b6e57`:
https://github.com/swagger-api/swagger-ui/tree/d157bfe091710f3a21d4c3be55985293d84b6e57

Unmodified distribution files and their upstream Git blob IDs:

- swagger-ui-bundle.js: cafec9bfd801f0903a8725406e11fbec1727746f
- swagger-ui.css: 15baa4d2fb1c90807f5737a1cbc1a67222c9898c
- swagger-ui-bundle.js.LICENSE.txt: af846f2f48ea4af0268cdc745b318c25eb96a6da
- LICENSE: d645695673349e3947e8e5ae42332d0ac3164cd7
- NOTICE: ab788a27d5bf625faf500f547bd249c6d1873780

Only index.html and initializer.js are project-specific. The Go binary embeds the
distribution and the authoritative api/openapi.yaml. No external runtime fetch
or standalone container is required. Upgrades must re-review the distribution,
licenses, security advisories and CSP compatibility.
