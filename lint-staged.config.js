export default {
  "*.go": "gofmt -w",
  "*.{js,ts}": "ultracite fix",
  "*.{json,yaml,yml,md,toml}": "oxfmt --write --no-error-on-unmatched-pattern",
};
