import js from '@eslint/js'
import globals from 'globals'
import pluginVue from 'eslint-plugin-vue'

// Policy (batch 0B): the existing code base only produces warnings, so the
// lint run is green today; files written from this batch on are strict and
// any problem in them fails `npm run lint`. Add new files to `strictFiles`.
const strictFiles = [
  'src/api.js',
  'src/boot.js',
  'src/error-codes.js',
  'src/composables/**/*.js',
  'src/components/Toast.vue',
  'src/components/ConfirmDialog.vue',
  'src/components/ReauthDialog.vue',
  'src/components/CsvExportButton.vue',
  'src/csv-export.js',
  'src/catalog-util.js',
  'src/catalog-surface.js',
  'src/components/Catalog*.vue',
  'src/pages/Catalog.vue',
  'src/pages/ConsoleCatalog.vue',
  'src/pages/PortalShop.vue',
  'src/**/*.test.js',
]

const recommended = [js.configs.recommended, ...pluginVue.configs['flat/recommended']]

function asWarnings(cfg) {
  if (!cfg.rules) return cfg
  const rules = {}
  for (const [name, value] of Object.entries(cfg.rules)) {
    const level = Array.isArray(value) ? value[0] : value
    const off = level === 'off' || level === 0
    if (off) rules[name] = value
    else rules[name] = Array.isArray(value) ? ['warn', ...value.slice(1)] : 'warn'
  }
  return { ...cfg, rules }
}

export default [
  { ignores: ['dist/**', 'node_modules/**'] },
  {
    files: ['**/*.{js,vue}'],
    languageOptions: { ecmaVersion: 'latest', sourceType: 'module', globals: { ...globals.browser } },
  },
  { files: ['*.config.js'], languageOptions: { globals: { ...globals.node } } },
  ...recommended.map(asWarnings),
  {
    // the formatting rules of the vue preset are style, not correctness
    files: ['**/*.vue'],
    rules: { 'vue/max-attributes-per-line': 'off', 'vue/singleline-html-element-content-newline': 'off', 'vue/html-self-closing': 'off' },
  },
  // strict: same rules, as errors
  ...recommended.map((cfg) => ({ ...cfg, files: strictFiles })),
  {
    files: strictFiles,
    rules: { 'vue/max-attributes-per-line': 'off', 'vue/singleline-html-element-content-newline': 'off', 'vue/html-self-closing': 'off', 'vue/multi-word-component-names': 'off' },
  },
]
