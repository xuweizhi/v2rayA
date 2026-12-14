# v2rayA-GUI

## Project setup
```
yarn install
```

### Compiles and hot-reloads for development
```
yarn serve
```

### Compiles and minifies for production
```
yarn build
```

### Tests

With Node.js 24 and Yarn Classic, `yarn test` runs the offline unit and
translation checks. To run the input component tests in Chromium, set
`BROWSER_PATH` to a Chrome or Chromium executable or install a local browser.

```sh
yarn playwright-core install --only-shell chromium
yarn test:browser
```

To also test the management UI, set `V2RAYA_TEST_SERVICE` and
`V2RAYA_TEST_CORE` to absolute paths to the two built binaries. The tests
start a Lite service on loopback with a temporary database. They use the
embedded UI unless `V2RAYA_TEST_WEB` points to a separate production build.
The CI job runs these tests in a network namespace with only loopback enabled.

### Lints files
```
yarn lint
```

### Customize configuration
See [Vite Configuration Reference](https://vitejs.dev/config/).
