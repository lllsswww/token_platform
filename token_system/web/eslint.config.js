import js from '@eslint/js'
import globals from 'globals'
import pluginVue from 'eslint-plugin-vue'

// Policy (batch 0B): the existing code base only produces warnings, so the
// lint run is green today; files written from this batch on are strict and
// any problem in them fails `npm run lint`. Add new files to `strictFiles`.
const strictFiles = [
  'src/api.js',
  'src/boot.js',
  'src/idle.js',
  'src/session-flow.js',
  'src/session-channel.js',
  'src/session-reason.js',
  'src/components/IdleDialog.vue',
  'src/error-codes.js',
  'src/composables/**/*.js',
  'src/components/Toast.vue',
  'src/components/ConfirmDialog.vue',
  'src/components/TenantSelect.vue',
  'src/components/PromptDialog.vue',
  'src/components/ReauthDialog.vue',
  'src/components/CsvExportButton.vue',
  'src/csv-export.js',
  'src/form-error.js',
  'src/catalog-util.js',
  'src/catalog-surface.js',
  'src/sku-pricing.js',
  'src/components/SkuPricing.vue',
  'src/pages/Prices.vue',
  'src/ambient.js',
  'src/motion-pref.js',
  'src/nav-groups.js',
  'src/global-search.js',
  'src/pool-view.js',
  'src/routes.js',
  'src/components/GlobalSearch.vue',
  'src/pages/ComputePools.vue',
  'src/pages/Inventory.vue',
  'src/inventory-view.js',
  'src/pages/Provisioning.vue',
  'src/provisioning-view.js',
  'src/provisioning-events.js',
  'src/force-release.js',
  'src/components/ForceReleaseDialog.vue',
  'src/pages/ResourceOverview.vue',
  'src/alert-view.js',
  'src/paged-list.js',
  'src/components/DataTable.vue',
  'src/export-range.js',
  'src/components/CsvExportButton.vue',
  'src/usage-summary.js',
  'src/components/PanelState.vue',
  'src/components/RangeSwitch.vue',
  'src/pages/Alerts.vue',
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
  {
    // batch 0C: the browser's native dialogs are gone for good. Use
    // useConfirm().ask / .askText and useToast() instead.
    files: ['src/**/*.{js,vue}'],
    rules: {
      'no-restricted-globals': [
        'error',
        { name: 'confirm', message: 'Use useConfirm().ask(...)' },
        { name: 'prompt', message: 'Use useConfirm().askText(...)' },
        { name: 'alert', message: 'Use useToast()' },
      ],
      'no-restricted-properties': [
        'error',
        { object: 'window', property: 'confirm', message: 'Use useConfirm().ask(...)' },
        { object: 'window', property: 'prompt', message: 'Use useConfirm().askText(...)' },
        { object: 'window', property: 'alert', message: 'Use useToast()' },
        { object: 'globalThis', property: 'confirm', message: 'Use useConfirm().ask(...)' },
        { object: 'globalThis', property: 'prompt', message: 'Use useConfirm().askText(...)' },
        { object: 'globalThis', property: 'alert', message: 'Use useToast()' },
      ],
    },
  },
  // strict: same rules, as errors
  ...recommended.map((cfg) => ({ ...cfg, files: strictFiles })),
  {
    files: strictFiles,
    rules: { 'vue/max-attributes-per-line': 'off', 'vue/singleline-html-element-content-newline': 'off', 'vue/html-self-closing': 'off', 'vue/multi-word-component-names': 'off' },
  },
]
