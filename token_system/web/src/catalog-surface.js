// The two audiences of /catalog differ only in these rules, so they are data
// instead of `portal ? a : b` scattered through the code:
//   consoleSurface - the platform operator manages the whole shelf and may
//                    order on behalf of a tenant;
//   portalShop     - a customer sees what is on sale and deliverable and
//                    orders for their own tenant.
// ConsoleCatalog.vue and PortalShop.vue each pass their own to
// useCatalogData / useCatalogShelf.
import { SKU_TYPES } from './catalog-util'

export const consoleSurface = {
  name: 'console',
  // may pick the tenant an order is created for (still needs tenant.read)
  pickTenant: true,
  // `filter` is the status selector of the toolbar: on_sale, off_sale or all
  skuInShelf: (item, filter) => filter === 'all' || item.status === filter,
  bundleInShelf: (item, filter) => filter === 'all' || item.status === filter,
  // headline counters on top of the page
  skuOnSale: (item) => item.status === 'on_sale',
  bundleTabOn: (view) => view === 'bundle',
  showBundles: (view) => view === 'all' || view === 'bundle',
  showSkus: (view) => view === 'all' || view === 'sku' || SKU_TYPES.includes(view),
  bundleEmpty: (filter) => (filter === 'off_sale' ? '没有已下架的套餐。' : '还没有套餐。点「编排套餐」，把几件单品配成一套。'),
  skuEmpty: (filter) => {
    if (filter === 'off_sale') return '没有已下架的单品。'
    if (filter === 'all') return '还没有商品。点「上架单品」添加。'
    return '还没有在售单品。点「上架单品」添加。'
  },
}

// The shop has three tabs (bundles, compose, single products); every other
// `?view=` value falls into one of them.
function portalTab(view) {
  if (view === 'compose') return 'compose'
  if (view === 'sku' || SKU_TYPES.includes(view)) return 'single'
  return 'bundle'
}

export const portalSurface = {
  name: 'portal',
  pickTenant: false,
  skuInShelf: (item) => item.status === 'on_sale' && !!item.delivery_ready,
  bundleInShelf: (item) => item.status === 'on_sale',
  skuOnSale: (item) => item.status === 'on_sale' && !!item.delivery_ready,
  portalTab,
  bundleTabOn: (view) => portalTab(view) === 'bundle',
  showBundles: (view) => portalTab(view) === 'bundle',
  showSkus: (view) => portalTab(view) === 'single',
  bundleEmpty: () => '还没有可买的套餐。可以先看单品。',
  skuEmpty: () => '还没有可买的单品。',
}
