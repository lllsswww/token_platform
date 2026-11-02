<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">在售单品</div>
      <div class="hero-money">{{ loading ? '…' : onSale.length }}</div>
      <p class="muted tiny">按 GPU、存储、网络分开买。这里只显示已经发布的价格。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">在售套餐</div>
      <div class="hero-money">{{ loading ? '…' : onSaleBundles.length }}</div>
      <p class="muted tiny">想一次配齐，直接选一套。里面的商品会一起开通。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">自动搭配</div>
      <div class="hero-money">{{ loading ? '…' : hintCount }}</div>
      <p class="muted tiny">{{ pairHint }}</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="kind-switch wrap" role="tablist" aria-label="商品范围">
      <button v-if="!portal" type="button" role="tab" :aria-selected="view === 'all'" :class="{ 'is-on': view === 'all' }" @click="setView('all')">全部</button>
      <button type="button" role="tab" :aria-selected="bundleTabOn" :class="{ 'is-on': bundleTabOn }" @click="setView('bundle')">套餐 {{ shelfBundles.length }}</button>
      <button type="button" role="tab" :aria-selected="view === 'compose'" :class="{ 'is-on': view === 'compose' }" @click="openComposeTab">自由搭配</button>
      <button v-if="portal" type="button" role="tab" :aria-selected="portalShelf === 'single'" :class="{ 'is-on': portalShelf === 'single' }" @click="setView('sku')">单品 {{ shelfSkus.length }}</button>
      <template v-if="!portal">
        <button type="button" role="tab" :aria-selected="view === 'compute'" :class="{ 'is-on': view === 'compute' }" @click="setView('compute')">GPU {{ skuCount('compute') }}</button>
        <button type="button" role="tab" :aria-selected="view === 'storage'" :class="{ 'is-on': view === 'storage' }" @click="setView('storage')">存储 {{ skuCount('storage') }}</button>
        <button type="button" role="tab" :aria-selected="view === 'network'" :class="{ 'is-on': view === 'network' }" @click="setView('network')">网络 {{ skuCount('network') }}</button>
      </template>
    </div>
    <p class="plaza-note">{{ viewNote }}</p>

    <div class="toolbar">
      <Can cap="sku.write">
        <button class="btn" type="button" @click="startCreate">上架单品</button>
      </Can>
      <Can cap="bundle.write">
        <button class="btn secondary" type="button" @click="startCreateBundle">编排套餐</button>
      </Can>
      <label v-if="!portal" class="inline-filter">
        状态
        <select v-model="shelfFilter">
          <option value="on_sale">在售</option>
          <option value="off_sale">已下架{{ offShelfCount ? `（${offShelfCount}）` : '' }}</option>
        </select>
      </label>
      <label class="inline-filter grow">
        搜索
        <input v-model="keyword" placeholder="搜索名称或商品编码" autocomplete="off" />
      </label>
    </div>

    <div ref="editorEl">
      <form v-if="skuEditing" class="inset-form" @submit.prevent="saveSku">
        <h2 class="section-label" style="margin-top:0;">{{ form.id ? '修改单品' : '上架一件单品' }}</h2>
        <div class="grid2">
          <div>
            <label>名称</label>
            <input v-model="form.name" required placeholder="例如 GPU H100 实例" />
          </div>
          <div>
            <label>商品编码</label>
            <input v-model="form.sku_code" required placeholder="sku-gpu-h100" autocomplete="off" :disabled="!!form.id" />
            <p class="muted tiny" style="margin-top:6px;">保存后不能改。单价按这个编码匹配已发布价格。</p>
          </div>
          <div>
            <label>类型</label>
            <select v-model="form.resource_type" :disabled="form.lockShape" @change="onTypeChange">
              <option value="compute">GPU</option>
              <option value="storage">存储</option>
              <option value="network">网络</option>
            </select>
          </div>
          <div>
            <label>怎么计费</label>
            <select v-model="form.billing_mode" :disabled="form.lockShape" @change="onBillChange">
              <option v-if="form.resource_type === 'compute'" value="metered">按量，用了再扣</option>
              <option value="subscription">包月</option>
            </select>
          </div>
          <div>
            <label>计费单位</label>
            <select v-model="form.bill_unit">
              <option v-for="u in unitChoices" :key="u.value" :value="u.value">{{ u.label }}</option>
            </select>
          </div>
          <div>
            <label>交付方式</label>
            <input value="开通实例" disabled />
          </div>
          <div>
            <label>是否在售</label>
            <select v-model="form.status">
              <option value="on_sale">在售</option>
              <option value="off_sale">下架</option>
            </select>
          </div>
          <div>
            <label>谁可以买</label>
            <select v-model="form.audience">
              <option value="all">企业和个人都能买</option>
              <option value="enterprise">只卖给企业</option>
              <option value="personal">只卖给个人</option>
            </select>
          </div>
          <div v-if="form.resource_type === 'compute'" style="grid-column: 1 / -1;">
            <label>开通时用的模型</label>
            <SearchSelect
              v-model="form.public_model"
              :options="modelOptions"
              :required="form.status === 'on_sale'"
              placeholder="选择已启用路由上的模型"
              search-placeholder="搜索模型"
            />
            <p class="muted tiny" style="margin-top:6px;">
              必须是路由页里已启用的模型。
              <router-link class="usage-link" to="/routes">去配置路由</router-link>
            </p>
          </div>
          <div v-if="form.resource_type === 'compute'">
            <label>算力资源池</label>
            <SearchSelect
              v-model="form.pool_id"
              :options="poolOptions"
              :required="form.status === 'on_sale'"
              placeholder="选择启用中的资源池"
              search-placeholder="搜索资源池"
            />
          </div>
          <div v-if="form.resource_type === 'compute'">
            <label>GPU 数量</label>
            <input v-model.number="form.gpu_count" type="number" min="1" step="1" required />
            <p class="muted tiny" style="margin-top:6px;">
              卡型和上限跟资源池走，避免填一套对不上的规格。
              <router-link class="usage-link" to="/compute/pools">去看资源池</router-link>
            </p>
          </div>
          <div v-if="form.resource_type === 'storage'">
            <label>容量（GB）</label>
            <input v-model.number="form.capacity_gb" type="number" min="1" step="1" required />
          </div>
          <div v-if="form.resource_type === 'network'">
            <label>带宽（Mbps）</label>
            <input v-model.number="form.bandwidth_mbps" type="number" min="1" step="1" required />
          </div>
          <div v-if="form.resource_type === 'storage' || form.resource_type === 'network'">
            <label>可售数量</label>
            <input v-model.number="form.stock" type="number" min="0" step="1" required />
          </div>
          <div v-if="form.resource_type === 'storage' || form.resource_type === 'network'">
            <label class="inline-filter">
              <input v-model="form.delivery_ready" type="checkbox" />
              可以真实交付，允许下单
            </label>
            <p class="muted tiny" style="margin-top:6px;">存储和网络如果还是模拟交付，默认不能下单。确认能开通后再勾选。</p>
          </div>
        </div>
        <p class="muted tiny" style="margin-top:10px;">{{ linkHint }} 单价不在这里填，按商品编码匹配已发布价格。</p>
        <div class="actions" style="margin-top:14px;">
          <button class="btn secondary" type="button" @click="skuEditing = false">取消</button>
          <button class="btn" type="submit" :disabled="saving">保存</button>
        </div>
      </form>

      <form v-if="bundleEditing" class="inset-form" @submit.prevent="saveBundle">
        <h2 class="section-label" style="margin-top:0;">{{ bundleForm.id ? '修改套餐' : '编排一套套餐' }}</h2>
        <div class="grid2">
          <div>
            <label>套餐名称</label>
            <input v-model="bundleForm.name" required placeholder="例如 GPU 工作站" />
          </div>
          <div>
            <label>场景</label>
            <select v-model="bundleForm.scenario_code">
              <option v-for="sc in scenarioChoices" :key="sc.code" :value="sc.code">{{ sc.name }}</option>
            </select>
            <p v-if="selectedScenario?.summary" class="muted tiny" style="margin-top:6px;">{{ selectedScenario.summary }}</p>
          </div>
          <div v-if="bundleForm.id">
            <label>编排来源</label>
            <input :value="bundleForm.bundle_type === 'custom' ? '定制套餐' : '平台套餐'" disabled />
          </div>
          <div>
            <label>是否在售</label>
            <select v-model="bundleForm.status">
              <option value="on_sale">在售</option>
              <option value="off_sale">下架</option>
            </select>
          </div>
          <div>
            <label>可用月数</label>
            <input v-model="bundleForm.duration_months" type="number" min="0" step="1" placeholder="不填表示不限时长" />
          </div>
        </div>
        <p class="muted tiny" style="margin-top:10px;">勾选要放进这套的商品，每件按 1 份。下单时还会按规则补上必须一起开通的网络和存储。结算价以已发布的价格为准。</p>
        <div v-if="hasCap('bundle.write')" style="margin-top:12px;">
          <button class="btn link" type="button" @click="scenarioCreating = !scenarioCreating">{{ scenarioCreating ? '收起新增场景' : '新增场景' }}</button>
          <div v-if="scenarioCreating" class="grid2" style="margin-top:8px;">
            <div>
              <label>场景编码</label>
              <input v-model="scenarioDraft.code" placeholder="例如 finetune" autocomplete="off" />
            </div>
            <div>
              <label>场景名称</label>
              <input v-model="scenarioDraft.name" placeholder="例如 微调" />
            </div>
            <div style="grid-column: 1 / -1;">
              <label>一行说明</label>
              <input v-model="scenarioDraft.summary" placeholder="显示在筛选和卡片上" />
            </div>
            <div style="grid-column: 1 / -1;">
              <p class="muted tiny">必须包含</p>
              <div class="check-grid">
                <label v-for="opt in scenarioTypeOptions" :key="opt.type" class="check">
                  <input v-model="scenarioDraft.required_types" type="checkbox" :value="opt.type" />
                  <span>{{ opt.label }}</span>
                </label>
              </div>
            </div>
            <div>
              <button class="btn secondary" type="button" :disabled="scenarioSaving" @click="saveScenario">保存场景</button>
            </div>
          </div>
        </div>
        <p v-if="!skuPickGroups.length" class="muted tiny" style="margin-top:10px;">还没有单品。先上架 GPU、存储或网络，再来编排套餐。</p>
        <div v-for="group in skuPickGroups" :key="group.type" style="margin-top:12px;">
          <p class="muted tiny">{{ group.label }}</p>
          <div class="check-grid">
            <label v-for="sku in group.items" :key="sku.id" class="check">
              <input v-model="bundleForm.sku_ids" type="checkbox" :value="sku.id" />
              <span>{{ sku.name }}</span>
              <span class="mono muted">{{ sku.sku_code }}</span>
              <span v-if="sku.status !== 'on_sale'" class="muted tiny">已下架</span>
            </label>
          </div>
        </div>
        <div class="actions" style="margin-top:14px;">
          <button class="btn secondary" type="button" @click="bundleEditing = false">取消</button>
          <button class="btn" type="submit" :disabled="saving || !bundleForm.sku_ids.length || !!bundleGap">保存套餐</button>
          <span v-if="bundleGap" class="tiny danger-text">{{ bundleGap }}</span>
        </div>
      </form>
    </div>

    <p v-if="loading" class="muted">正在整理商品…</p>

    <template v-else>
      <template v-if="showCompose">
        <h2 class="section-label">自由搭配</h2>
        <div class="kind-switch wrap" role="tablist" aria-label="自由搭配步骤">
          <button v-for="(label, index) in composeLabels" :key="label" type="button" :class="{ 'is-on': composeStep === index }" :disabled="index > composeStep" @click="composeStep = index">{{ index + 1 }}. {{ label }}</button>
        </div>
        <p class="plaza-note">{{ composeStepNote }}</p>
        <p v-if="composeStep < 3 && composeStepBlocked" class="tiny danger-text">{{ composeStepBlocked }}</p>
        <div v-if="composeStep < 3 && composeOptions(composeCurrentType).length" class="sku-grid">
          <button
            v-for="item in composeOptions(composeCurrentType)"
            :key="item.sku_code"
            type="button"
            class="sku-card is-button"
            :class="{ 'is-picked': composePick[composeCurrentType] === item.sku_code }"
            @click="pickCompose(composeCurrentType, item.sku_code)"
          >
            <div class="sku-type">{{ typeLabel(item.resource_type) }}</div>
            <div class="account-name">{{ item.name }}</div>
            <div class="muted tiny">{{ composeSpecLine(item) }}</div>
            <div class="sku-price" style="font-size:1.2rem;">
              <span class="cur">{{ item.price?.currency || 'CNY' }}</span>
              {{ priceText(item) }}
              <span class="unit">{{ priceUnit(item) }}</span>
            </div>
            <p v-if="item.inventory && !item.inventory.unlimited" class="muted tiny">还可卖 {{ item.inventory.available }} / {{ item.inventory.capacity }}</p>
          </button>
        </div>
        <div v-if="composeStep === 3">
          <div v-if="canPickTenant" style="margin:12px 0;">
            <label>开通到哪个租户</label>
            <TenantSelect v-model="checkoutTenant" :tenants="tenants" required placeholder="选择租户" />
          </div>
          <p class="muted tiny">{{ composeSameAsBundle ? '没有改商品，将按原套餐下单。' : '按已选的三件商品下单。' }}</p>
          <p v-if="previewLoading" class="muted tiny">正在计算应付金额…</p>
          <div v-else-if="previewError" class="alert err">{{ previewError }}</div>
          <ul v-else class="step-list" style="margin:12px 0;">
            <li v-for="row in preview" :key="row.sku_code">
              <strong>{{ row.name || row.sku_code }}</strong>
              <span v-if="row.auto_bound" class="badge warn" style="margin-left:8px;">自动带上</span>
              <p class="muted tiny">
                {{ typeLabel(row.resource_type) }} · {{ row.billing_mode === 'subscription' ? '包月' : '按量' }}
                <template v-if="qtySuffix(row.quantity)">{{ qtySuffix(row.quantity) }}</template>
                · {{ formatMoney(row.amount || 0) }}
              </p>
            </li>
          </ul>
          <div class="sku-price" style="font-size:22px;">应付 {{ formatMoney(previewTotal) }}</div>
        </div>
        <div class="actions" style="margin-top:14px;">
          <button v-if="composeStep > 0" class="btn secondary" type="button" @click="composeStep -= 1">上一步</button>
          <button v-if="composeStep < 3" class="btn" type="button" :disabled="!canComposeNext" @click="composeStep += 1">下一步</button>
          <button v-else class="btn" type="button" :disabled="previewLoading || !!previewError || submitting || !preview.length" @click="placeComposeOrder">创建订单</button>
        </div>
      </template>

      <template v-if="showBundles">
        <h2 class="section-label">套餐</h2>
        <div v-if="activeScenarios.length || hasOtherBundles" class="kind-switch wrap" role="tablist" aria-label="套餐场景">
          <button type="button" :class="{ 'is-on': scenarioFilter === 'all' }" @click="scenarioFilter = 'all'">全部</button>
          <button v-for="sc in activeScenarios" :key="sc.code" type="button" :class="{ 'is-on': scenarioFilter === sc.code }" @click="scenarioFilter = sc.code">{{ sc.name }}</button>
          <button v-if="hasOtherBundles" type="button" :class="{ 'is-on': scenarioFilter === 'other' }" @click="scenarioFilter = 'other'">其他</button>
        </div>
        <p v-if="activeScenarioSummary" class="plaza-note">{{ activeScenarioSummary }}</p>
        <p v-if="!filteredBundles.length" class="plaza-note">{{ bundleEmpty }}</p>
        <div v-else class="sku-grid">
          <article v-for="item in filteredBundles" :key="'b' + item.id" class="sku-card is-bundle" :class="{ off: item.status !== 'on_sale' }">
            <header class="sku-card-head">
              <div>
                <div class="sku-type">{{ item.scenario_name || '套餐' }}</div>
                <div class="account-name">{{ item.name }}</div>
                <div class="muted tiny">{{ bundleSubtitle(item) }}</div>
              </div>
              <span class="badge" :class="item.status === 'on_sale' ? 'tone-available' : 'off'">
                {{ item.status === 'on_sale' ? '在售' : '已下架' }}
              </span>
            </header>
            <div class="offer-rows">
              <div v-for="it in item.items" :key="it.sku_code" class="offer-row">
                <strong>{{ it.sku_name || it.sku_code }}</strong>
                <span>{{ typeLabel(it.resource_type) }}{{ qtySuffix(it.quantity) }}</span>
              </div>
            </div>
            <div class="sku-price" style="font-size:1.35rem;">
              <template v-if="bundleQuote(item).showOpening">
                <span class="cur">{{ bundleQuote(item).currency }}</span>
                {{ formatMoney(bundleQuote(item).opening) }}
                <span class="unit">开通参考</span>
              </template>
              <template v-else-if="bundleQuote(item).metered && !bundleQuote(item).unpublished">开通后按用量计</template>
              <template v-else>确认时看应付</template>
            </div>
            <p class="muted tiny">{{ bundlePriceHint(item) }}</p>
            <div v-for="h in item.bind_hints" :key="h.target_sku_code + h.relation" class="hint-chip">{{ h.hint }}</div>
            <p v-if="bundleBlock(item)" class="tiny danger-text">{{ bundleBlock(item) }}</p>
            <div class="actions" style="margin-top:auto; justify-content:flex-start;">
              <Can cap="order.write">
                <button
                  v-if="item.status === 'on_sale'"
                  class="btn btn-sm"
                  type="button"
                  :disabled="!!bundleBlock(item)"
                  @click="openBundleCheckout(item)"
                >{{ portal ? '选这套' : '下单这套' }}</button>
                <button
                  v-if="canAdjustBundle(item)"
                  class="btn secondary btn-sm"
                  type="button"
                  @click="adjustBundle(item)"
                >按这套调整</button>
              </Can>
              <Can cap="bundle.write">
                <button class="btn link" type="button" @click="startEditBundle(item)">编辑</button>
                <button class="btn link" type="button" @click="toggleBundleShelf(item)">
                  {{ item.status === 'on_sale' ? '下架' : '重新上架' }}
                </button>
              </Can>
            </div>
          </article>
        </div>
      </template>

      <template v-if="showSkus">
        <h2 class="section-label">单品</h2>
        <p v-if="!filteredSkus.length" class="plaza-note">{{ skuEmpty }}</p>
        <div v-else class="sku-grid">
          <article v-for="item in filteredSkus" :key="item.id" class="sku-card" :class="{ off: item.status !== 'on_sale' }">
            <header class="sku-card-head">
              <div>
                <div class="sku-type">{{ typeLabel(item.resource_type) }}</div>
                <div class="account-name">{{ item.name }}</div>
                <div class="muted tiny mono">{{ item.sku_code }} · {{ billLabel(item.billing_mode) }}</div>
                <div class="tiny" :class="bindingOk(item) ? 'muted' : ''">
                  {{ bindingLabel(item) }}
                  <span v-if="item.status === 'on_sale' && !bindingOk(item)" class="badge warn">还没配齐</span>
                </div>
              </div>
              <div style="display:flex; flex-direction:column; align-items:flex-end; gap:6px;">
                <span class="badge" :class="item.status === 'on_sale' ? 'tone-available' : 'off'">
                  {{ item.status === 'on_sale' ? '在售' : '已下架' }}
                </span>
                <span v-if="audienceLabel(item.audience)" class="badge">{{ audienceLabel(item.audience) }}</span>
                <span v-if="!item.delivery_ready" class="badge warn">还不能交付</span>
              </div>
            </header>
            <div class="sku-price">
              <span class="cur">{{ item.price?.currency || 'CNY' }}</span>
              {{ priceText(item) }}
              <span class="unit">{{ priceUnit(item) }}</span>
            </div>
            <p class="muted tiny">{{ item.price?.price_hint || '还没有发布价格' }}</p>
            <div v-if="item.inventory && !item.inventory.unlimited" class="muted tiny">
              还可卖 {{ item.inventory.available }} / {{ item.inventory.capacity }}
              <div class="meter" :class="{ warn: item.inventory.available <= 1 }">
                <span :style="{ width: invPct(item) + '%' }"></span>
              </div>
            </div>
            <div v-for="h in item.bind_hints" :key="h.target_sku_code + h.relation" class="hint-chip">{{ h.hint }}</div>
            <p v-if="orderBlock(item)" class="tiny danger-text">{{ orderBlock(item) }}</p>
            <div class="actions" style="margin-top:auto; justify-content:flex-start;">
              <Can cap="order.write">
                <button
                  v-if="item.status === 'on_sale'"
                  class="btn btn-sm"
                  type="button"
                  :disabled="!!orderBlock(item)"
                  @click="openSkuCheckout(item)"
                >{{ portal ? '立即开通' : '下单开通' }}</button>
              </Can>
              <Can cap="sku.write">
                <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
                <button class="btn link" type="button" @click="toggleShelf(item)">
                  {{ item.status === 'on_sale' ? '下架' : '重新上架' }}
                </button>
                <button v-if="item.deletable" class="btn link" type="button" @click="remove(item)">删除</button>
                <span v-else-if="item.refs?.live" class="muted tiny">还有开通中的实例，先释放再删</span>
                <span v-else class="muted tiny">先从套餐或搭配规则里去掉</span>
              </Can>
            </div>
          </article>
        </div>
      </template>
    </template>
  </section>

  <div v-if="checkout" class="checkout-mask" @click.self="checkout = null">
    <section class="card checkout-panel" role="dialog" aria-modal="true" :aria-label="checkoutTitle">
      <h2 class="section-label" style="margin-top:0;">{{ checkoutTitle }}</h2>
      <p class="muted tiny">按量的部分这次应付是 0，用了再扣。包月费用已经算在下面：支付后入账，开通时扣回这一笔，不会从原来的余额再扣一次。必须一起开通的网络和存储会自动加进来。</p>
      <div v-if="canPickTenant" style="margin:12px 0;">
        <label>开通到哪个租户</label>
        <TenantSelect v-model="checkoutTenant" :tenants="tenants" required placeholder="选择租户" />
      </div>
      <p v-if="previewLoading" class="muted tiny" style="margin-top:12px;">正在计算应付金额…</p>
      <div v-else-if="previewError" class="alert err">{{ previewError }}</div>
      <ul v-else class="step-list" style="margin:12px 0;">
        <li v-for="row in preview" :key="row.sku_code">
          <strong>{{ row.name || row.sku_code }}</strong>
          <span v-if="row.auto_bound" class="badge warn" style="margin-left:8px;">自动带上</span>
          <p class="muted tiny">
            {{ typeLabel(row.resource_type) }} · {{ row.billing_mode === 'subscription' ? '包月' : '按量' }}
            <template v-if="qtySuffix(row.quantity)">{{ qtySuffix(row.quantity) }}</template>
            · {{ formatMoney(row.amount || 0) }}
          </p>
        </li>
      </ul>
      <div class="sku-price" style="font-size:22px;">应付 {{ formatMoney(previewTotal) }}</div>
      <p class="muted tiny">确认后生成订单。支付和关闭在订单里完成，付完才会开通。</p>
      <div class="actions" style="margin-top:16px;">
        <button class="btn secondary" type="button" @click="checkout = null">返回</button>
        <button class="btn" type="button" :disabled="previewLoading || !!previewError || submitting || !preview.length" @click="placeOrder">创建订单</button>
      </div>
    </section>
  </div>
</template>

<script setup>
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import SearchSelect from '../components/SearchSelect.vue'
import TenantSelect from '../components/TenantSelect.vue'
import { BILL_UNITS, billUnitLabel, defaultBillUnit } from '../bill-unit'
import { toMillionPrice } from '../token-price'

const route = useRoute()
const router = useRouter()
const items = ref([])
const bundles = ref([])
const scenarios = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const shelfFilter = ref('on_sale')
const keyword = ref('')
const view = ref(normalizeView(route.query.view))
const checkout = ref(null)
const checkoutTenant = ref('')
const preview = ref([])
const previewError = ref('')
const previewLoading = ref(false)
const submitting = ref(false)
const skuEditing = ref(false)
const bundleEditing = ref(false)
const saving = ref(false)
const loading = ref(true)
const editorEl = ref(null)
const portal = computed(() => session.data_scope?.type === 'tenant')
const canPickTenant = computed(() => hasCap('tenant.read') && !portal.value)

const bundleForm = reactive({
  id: 0,
  name: '',
  status: 'on_sale',
  duration_months: '',
  sku_ids: [],
  scenario_code: 'general',
  bundle_type: 'standard',
})
const scenarioFilter = ref('all')
const scenarioCreating = ref(false)
const scenarioSaving = ref(false)
const scenarioDraft = reactive({
  code: '',
  name: '',
  summary: '',
  required_types: [],
})
const scenarioTypeOptions = [
  { type: 'compute', label: 'GPU' },
  { type: 'storage', label: '存储' },
  { type: 'network', label: '网络' },
]
const composeLabels = ['GPU', '存储', '网络', '确认']
const composeStep = ref(0)
const composePick = reactive({ compute: '', storage: '', network: '' })
const composeOrigin = ref(null)

const targets = ref({ models: [], pools: [] })
const targetsLoaded = ref(false)

function emptyForm() {
  return {
    id: 0,
    sku_code: '',
    name: '',
    resource_type: 'compute',
    billing_mode: 'metered',
    bill_unit: 'gpu_second',
    delivery_mode: 'provisioned',
    status: 'on_sale',
    audience: 'all',
    delivery_ready: true,
    public_model: '',
    pool_id: '',
    gpu_count: 1,
    capacity_gb: 100,
    bandwidth_mbps: 1000,
    stock: 50,
    enforce_models: false,
    lockShape: false,
  }
}
const form = ref(emptyForm())

function normalizeView(v) {
  const raw = Array.isArray(v) ? v[0] : v
  if (raw === 'compose') return 'compose'
  if (raw === 'sku' || raw === 'single') return 'sku'
  if (raw === 'bundle' || raw === 'bundles' || raw === 'combo') return 'bundle'
  if (raw === 'compute' || raw === 'gpu') return 'compute'
  if (raw === 'storage') return 'storage'
  if (raw === 'network') return 'network'
  return 'all'
}

const modelOptions = computed(() => {
  const models = targets.value.models || []
  const opts = models.map((m) => ({ value: m, label: m }))
  const cur = form.value.public_model
  if (cur && !models.includes(cur)) opts.unshift({ value: cur, label: cur, hint: '路由未启用' })
  return opts
})
const poolOptions = computed(() => {
  const pools = targets.value.pools || []
  const opts = pools.map((p) => ({
    value: String(p.id),
    label: p.name || `资源池 #${p.id}`,
    hint: `${p.gpu_type || '未标卡型'} · 可用 ${p.available ?? 0}/${p.capacity ?? 0}`,
  }))
  const cur = String(form.value.pool_id || '')
  if (cur && !opts.some((o) => o.value === cur)) {
    opts.unshift({ value: cur, label: `资源池 #${cur}`, hint: '未启用或不存在' })
  }
  return opts
})
const linkHint = computed(() => {
  if (form.value.resource_type === 'compute') return '在售时要关联启用中的资源池和模型。下单时再按资源池剩余卡数核对。'
  if (form.value.resource_type === 'storage') return '平台没有独立存储池，开通时按这里的容量创建。在售时容量和可售数量都要填。模拟交付默认不能下单。'
  return '平台没有独立带宽池，开通时按这里的带宽创建。在售时带宽和可售数量都要填。模拟交付默认不能下单。'
})
const unitChoices = computed(() => {
  const preferred = defaultBillUnit(form.value.resource_type, form.value.billing_mode)
  const allow = new Set([preferred, 'image', 'video_second', 'chars_10k'])
  return BILL_UNITS.filter((u) => allow.has(u.value))
})
const portalShelf = computed(() => {
  if (view.value === 'compose') return 'compose'
  if (view.value === 'sku' || view.value === 'compute' || view.value === 'storage' || view.value === 'network') return 'single'
  return 'bundle'
})
const bundleTabOn = computed(() => (portal.value ? portalShelf.value === 'bundle' : view.value === 'bundle'))
const showCompose = computed(() => view.value === 'compose')
const showBundles = computed(() => {
  if (showCompose.value) return false
  if (portal.value) return portalShelf.value === 'bundle'
  return view.value === 'all' || view.value === 'bundle'
})
const showSkus = computed(() => {
  if (showCompose.value) return false
  if (portal.value) return portalShelf.value === 'single'
  return view.value === 'all' || view.value === 'sku' || ['compute', 'storage', 'network'].includes(view.value)
})
const skuViewType = computed(() => (['compute', 'storage', 'network'].includes(view.value) ? view.value : ''))

function skuInShelf(item) {
  if (portal.value) return item.status === 'on_sale' && !!item.delivery_ready
  return item.status === shelfFilter.value
}
function bundleInShelf(item) {
  if (portal.value) return item.status === 'on_sale'
  return item.status === shelfFilter.value
}
function matchesKeyword(parts) {
  const q = keyword.value.trim().toLowerCase()
  if (!q) return true
  return parts.some((part) => String(part || '').toLowerCase().includes(q))
}

const shelfSkus = computed(() => items.value.filter(skuInShelf))
const shelfBundles = computed(() => bundles.value.filter(bundleInShelf))
const filteredSkus = computed(() => shelfSkus.value.filter((item) => {
  if (skuViewType.value && item.resource_type !== skuViewType.value) return false
  return matchesKeyword([item.name, item.sku_code])
}))
const activeScenarios = computed(() => scenarios.value.filter((sc) => sc.status !== 'disabled'))
const activeScenarioCodes = computed(() => new Set(activeScenarios.value.map((sc) => sc.code)))
const hasOtherBundles = computed(() => shelfBundles.value.some((item) => !activeScenarioCodes.value.has(item.scenario_code || 'general')))
const activeScenarioSummary = computed(() => {
  const sc = activeScenarios.value.find((item) => item.code === scenarioFilter.value)
  return sc?.summary || ''
})
const scenarioChoices = computed(() => {
  const list = activeScenarios.value.slice()
  const cur = bundleForm.scenario_code
  if (cur && !list.some((sc) => sc.code === cur)) {
    const named = bundles.value.find((item) => item.scenario_code === cur)
    list.push({ code: cur, name: named?.scenario_name || '当前场景', summary: named?.scenario_summary || '', required_types: [], status: 'disabled' })
  }
  return list
})
const selectedScenario = computed(() => scenarioChoices.value.find((sc) => sc.code === bundleForm.scenario_code) || null)
const bundleGap = computed(() => {
  const need = selectedScenario.value?.required_types || []
  if (!need.length) return ''
  const have = new Set()
  for (const id of bundleForm.sku_ids) {
    const sku = items.value.find((item) => item.id === id)
    if (sku) have.add(sku.resource_type)
  }
  const names = { compute: 'GPU', storage: '存储', network: '网络' }
  const missing = need.filter((typ) => !have.has(typ)).map((typ) => names[typ] || typ)
  return missing.length ? `还缺${missing.join('、')}，保存前请勾选。` : ''
})
const filteredBundles = computed(() => shelfBundles.value.filter((item) => {
  if (!bundleMatchesScenario(item)) return false
  const parts = [item.name, item.scenario_name]
  for (const it of item.items || []) parts.push(it.sku_name, it.sku_code)
  return matchesKeyword(parts)
}))
const onSale = computed(() => items.value.filter((x) => x.status === 'on_sale' && (!portal.value || x.delivery_ready)))
const onSaleBundles = computed(() => bundles.value.filter((x) => x.status === 'on_sale'))
const offShelfCount = computed(() => (
  items.value.filter((x) => x.status !== 'on_sale').length
  + bundles.value.filter((x) => x.status !== 'on_sale').length
))
const hintCount = computed(() => items.value.reduce((n, x) => n + (x.bind_hints?.length || 0), 0))
const pairHint = computed(() => (
  hintCount.value
    ? '买 GPU 时，必须的网络和存储会一起算进订单。'
    : '目前没有必须一起买的搭配。'
))
const viewNote = computed(() => ({
  all: '套餐一次配齐；自由搭配自己选 GPU、存储和网络；单品用来只补其中一类。',
  bundle: '按场景挑选。一套里的商品会一起开通。',
  compose: '依次选择 GPU、存储和网络。确认时按已发布价格加总。',
  sku: '单品用来在已有资源之外单独扩容。只买存储或网络时，不会自动再带 GPU。',
  compute: '买 GPU 时，必须的网络和存储会自动加进订单，不用再单独找。',
  storage: '存储按容量卖。卖完就不能再下单。',
  network: '网络按带宽卖。卖完就不能再下单。',
}[view.value] || ''))
const bundleEmpty = computed(() => {
  if (keyword.value.trim()) return '没有名称对得上的套餐。'
  if (!portal.value && shelfFilter.value === 'off_sale') return '没有已下架的套餐。'
  if (portal.value) return '还没有可买的套餐。可以先看单品。'
  return '还没有套餐。点「编排套餐」，把几件单品配成一套。'
})
const skuEmpty = computed(() => {
  if (keyword.value.trim() || skuViewType.value) return '没有符合条件的单品。'
  if (portal.value) return '还没有可买的单品。'
  if (shelfFilter.value === 'off_sale') return '没有已下架的单品。'
  return '还没有在售单品。点「上架单品」添加。'
})
const skuPickGroups = computed(() => ['compute', 'storage', 'network']
  .map((type) => ({
    type,
    label: typeLabel(type),
    items: items.value.filter((sku) => sku.resource_type === type),
  }))
  .filter((group) => group.items.length))
const previewTotal = computed(() => preview.value.reduce((n, x) => n + Number(x.amount || 0), 0))
const checkoutTitle = computed(() => {
  if (!checkout.value) return ''
  if (checkout.value.mode === 'bundle') return `开通套餐「${checkout.value.bundle.name}」`
  return `开通「${checkout.value.sku.name}」`
})

function skuCount(type) {
  return shelfSkus.value.filter((item) => item.resource_type === type).length
}
function typeLabel(t) {
  return { token: 'Token', compute: 'GPU', storage: '存储', network: '网络' }[t] || t || '商品'
}
function billLabel(t) {
  return t === 'subscription' ? '包月' : '按量'
}
function audienceLabel(a) {
  if (a === 'enterprise') return '只卖给企业'
  if (a === 'personal') return '只卖给个人'
  return ''
}
function durationText(item) {
  return item.duration_months ? `可用 ${item.duration_months} 个月` : '不限使用时长'
}
function bundleSubtitle(item) {
  const bits = []
  if (item.scenario_summary) bits.push(item.scenario_summary)
  bits.push(durationText(item))
  return bits.join(' · ')
}
function bundleMatchesScenario(item) {
  const code = item.scenario_code || 'general'
  if (scenarioFilter.value === 'all') return true
  if (scenarioFilter.value === 'other') return !activeScenarioCodes.value.has(code)
  return code === scenarioFilter.value
}
function canAdjustBundle(item) {
  const rows = item?.items || []
  if (rows.length !== 3) return false
  const types = new Set(rows.map((it) => it.resource_type))
  return types.size === 3 && types.has('compute') && types.has('storage') && types.has('network')
}
function outsideSaleWindow(item) {
  const now = Date.now()
  const from = item.effective_from ? Date.parse(item.effective_from) : NaN
  const to = item.effective_to ? Date.parse(item.effective_to) : NaN
  if (Number.isFinite(from) && from > now) return true
  if (Number.isFinite(to) && to < now) return true
  return false
}
function composeReason(item) {
  if (!item || item.status !== 'on_sale' || outsideSaleWindow(item)) return '未上架'
  if (!item.delivery_ready) return '还不能交付'
  if (item.billing_mode !== 'metered' && !item.price?.has_published) return '未发布价格'
  if (item.inventory && !item.inventory.unlimited && Number(item.inventory.available) <= 0) return '库存为 0'
  if (!bindingOk(item)) return '关联的模型或资源没启用'
  return ''
}
function composeOptions(type) {
  return items.value.filter((item) => item.resource_type === type && !composeReason(item))
}
function composeEmptyReason(type) {
  const all = items.value.filter((item) => item.resource_type === type)
  if (!all.length) return '这一步没有可选商品。可能是未上架、受众不符、还不能交付、未发布价格，或库存为 0。'
  const reasons = [...new Set(all.map(composeReason).filter(Boolean))]
  return reasons.length ? `这一步没有可选商品：${reasons.join('、')}。` : '这一步没有可选商品。'
}
const composeCurrentType = computed(() => ['compute', 'storage', 'network'][composeStep.value] || '')
const composeStepBlocked = computed(() => {
  if (composeStep.value >= 3) return ''
  const type = composeCurrentType.value
  const options = composeOptions(type)
  if (!options.length) return composeEmptyReason(type)
  const picked = composePick[type]
  if (picked && !options.some((item) => item.sku_code === picked)) {
    const sku = items.value.find((item) => item.sku_code === picked)
    return `已选的商品现在不能买：${composeReason(sku) || '不可选'}`
  }
  return ''
})
const canComposeNext = computed(() => {
  if (composeStep.value >= 3 || composeStepBlocked.value) return false
  const type = composeCurrentType.value
  return !!composePick[type] && composeOptions(type).some((item) => item.sku_code === composePick[type])
})
const composeSameAsBundle = computed(() => {
  const origin = composeOrigin.value
  if (!origin) return false
  const now = [composePick.compute, composePick.storage, composePick.network].filter(Boolean).slice().sort()
  const prev = origin.codes.slice().sort()
  return now.length === prev.length && now.every((code, index) => code === prev[index])
})
const composeStepNote = computed(() => {
  if (composeStep.value === 0) return '选一件 GPU。需要同时选择存储和网络，不会被限定成某一个商品编码。'
  if (composeStep.value === 1) return '选一件存储。容量是这件商品自己的规格，不能在这里改数字。'
  if (composeStep.value === 2) return '选一件网络。带宽是这件商品自己的规格，不能在这里改数字。'
  return '确认三件商品和应付金额。按量的 GPU 这次应付是 0，包月费用已经加总。'
})
function composeSpecLine(item) {
  const spec = specOf(item)
  if (item.resource_type === 'compute') {
    const pool = spec.pool_id ? `资源池 #${spec.pool_id}` : '未关联资源池'
    const model = spec.model || spec.public_model || '未关联模型'
    return `${spec.gpu_type || '卡型未标'} × ${spec.gpu_count || 1} · ${pool} · 模型 ${model}`
  }
  if (item.resource_type === 'storage') return `容量 ${spec.capacity_gb || '—'} GB`
  return `带宽 ${spec.bandwidth_mbps || '—'} Mbps`
}
function resetCompose() {
  composeOrigin.value = null
  composePick.compute = ''
  composePick.storage = ''
  composePick.network = ''
  composeStep.value = 0
  preview.value = []
  previewError.value = ''
}
function openComposeTab() {
  if (view.value !== 'compose') resetCompose()
  setView('compose')
}
function pickCompose(type, code) {
  composePick[type] = code
  const order = ['compute', 'storage', 'network']
  const start = order.indexOf(type)
  for (const later of order.slice(start + 1)) {
    const cur = composePick[later]
    if (cur && !composeOptions(later).some((item) => item.sku_code === cur)) composePick[later] = ''
  }
}
function adjustBundle(item) {
  const byType = {}
  for (const it of item.items || []) byType[it.resource_type] = it.sku_code
  composeOrigin.value = {
    bundleId: item.id,
    codes: (item.items || []).map((it) => it.sku_code).filter(Boolean),
  }
  composePick.compute = byType.compute || ''
  composePick.storage = byType.storage || ''
  composePick.network = byType.network || ''
  composeStep.value = 0
  setView('compose')
}
function qtySuffix(q) {
  const n = Number(q)
  if (!Number.isFinite(n) || n === 1) return ''
  return ` × ${n}`
}
function formatMoney(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return '—'
  if (n === 0) return '0.00'
  if (n >= 1) return n.toFixed(2)
  return n.toFixed(4)
}
function priceText(item) {
  const p = item.price || {}
  if (!p.has_published) return '待发布'
  if (item.billing_mode === 'metered' && Number(p.unit_price || 0) > 0) return formatMoney(p.unit_price)
  if (item.resource_type === 'token') return `${toMillionPrice(p.input_price)} / ${toMillionPrice(p.output_price)}`
  if (Number(p.unit_price || 0) > 0) return formatMoney(p.unit_price)
  return '按量计费'
}
function priceUnit(item) {
  if (!item.price?.has_published) return ''
  const label = item.bill_unit_label || billUnitLabel(item.bill_unit)
  return label ? `/ ${label}` : ''
}
function invPct(item) {
  const cap = item.inventory?.capacity || 0
  if (!cap) return 0
  return Math.max(4, Math.round((item.inventory.available / cap) * 100))
}
function skuByCode(code) {
  return items.value.find((item) => item.sku_code === code)
}
function bundleQuote(bundle) {
  let opening = 0
  let currency = 'CNY'
  let metered = 0
  let unpublished = 0
  let priced = 0
  for (const it of bundle.items || []) {
    const sku = skuByCode(it.sku_code)
    if (!sku?.price?.has_published) {
      unpublished += 1
      continue
    }
    currency = sku.price.currency || currency
    const qty = Number(it.quantity || 1) || 1
    if (sku.billing_mode === 'metered') {
      metered += 1
      continue
    }
    priced += 1
    opening += Number(sku.price.unit_price || 0) * qty
  }
  return {
    opening,
    currency,
    metered,
    unpublished,
    priced,
    showOpening: priced > 0 && opening > 0,
  }
}
function bundlePriceHint(bundle) {
  const quote = bundleQuote(bundle)
  if (quote.unpublished) return '有商品还没发布价格。创建订单前会按生效价算出应付。'
  if (quote.metered && quote.showOpening) return '按量商品这次不收费，用了再扣。'
  if (quote.metered) return '这套按用量计费，开通时不收费。'
  return '这是已发布价格加总的开通参考，以确认订单时的金额为准。'
}

function tenantId() {
  if (checkoutTenant.value) return Number(checkoutTenant.value)
  return session.data_scope?.tenant_id || Number(tenants.value[0]?.id || 0)
}

function setView(next) {
  if (next !== view.value) {
    skuEditing.value = false
    bundleEditing.value = false
    view.value = next
  }
  const query = { ...route.query }
  if (next === 'all') delete query.view
  else query.view = next
  const current = route.query.view
  const unchanged = next === 'all' ? current == null || current === '' : current === next
  if (!unchanged) router.replace({ path: '/catalog', query }).catch(() => {})
}

function scrollEditor() {
  nextTick(() => editorEl.value?.scrollIntoView({ behavior: 'smooth', block: 'start' }))
}

async function reload() {
  error.value = ''
  try {
    const [skuData, bundleData, scenarioData] = await Promise.all([
      api.listSKUs(),
      api.listBundles(),
      api.listBundleScenarios(hasCap('bundle.write')),
    ])
    items.value = (skuData.items || []).filter((x) => x.resource_type !== 'token')
    bundles.value = bundleData.items || []
    scenarios.value = scenarioData.items || []
    if (scenarioFilter.value !== 'all' && scenarioFilter.value !== 'other' && !activeScenarioCodes.value.has(scenarioFilter.value)) {
      scenarioFilter.value = 'all'
    }
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

async function loadComposePreview() {
  if (composeSameAsBundle.value && composeOrigin.value) {
    await openPreview(`bundle_id=${composeOrigin.value.bundleId}`)
    return
  }
  const codes = [composePick.compute, composePick.storage, composePick.network].filter(Boolean)
  if (codes.length !== 3) {
    preview.value = []
    previewError.value = '请先选齐 GPU、存储和网络。'
    return
  }
  await openPreview(`sku_code=${codes.map(encodeURIComponent).join(',')}&compose=1`)
}

async function openPreview(query) {
  preview.value = []
  previewError.value = ''
  previewLoading.value = true
  if (canPickTenant.value && !checkoutTenant.value && tenants.value[0]) {
    checkoutTenant.value = String(tenants.value[0].id)
  }
  try {
    const data = await api.previewPlan(query)
    preview.value = data.items || []
    if (!preview.value.length) previewError.value = '这单里没有可开通的商品。'
  } catch (e) {
    previewError.value = e.message
  } finally {
    previewLoading.value = false
  }
}

async function openSkuCheckout(item) {
  if (orderBlock(item)) return
  checkout.value = { mode: 'sku', sku: item, bundle: null }
  await openPreview(`sku_code=${encodeURIComponent(item.sku_code)}`)
}

async function openBundleCheckout(item) {
  if (bundleBlock(item)) return
  checkout.value = { mode: 'bundle', sku: null, bundle: item }
  await openPreview(`bundle_id=${item.id}`)
}

async function placeOrder() {
  const tenant_id = tenantId()
  if (!tenant_id) {
    previewError.value = '请选择要开通的租户。'
    return
  }
  submitting.value = true
  previewError.value = ''
  try {
    const body = { tenant_id }
    if (checkout.value.mode === 'bundle') body.bundle_id = checkout.value.bundle.id
    else body.sku_code = checkout.value.sku.sku_code
    const row = await api.createOrder(body)
    notice.value = `已创建 ${row.order_no}。请到订单里完成支付。`
    checkout.value = null
    resetCompose()
    router.push('/orders')
  } catch (e) {
    previewError.value = e.message
  } finally {
    submitting.value = false
  }
}

async function toggleShelf(item) {
  error.value = ''
  try {
    await api.updateSKU(item.id, {
      sku_code: item.sku_code,
      name: item.name,
      resource_type: item.resource_type,
      delivery_mode: item.delivery_mode,
      billing_mode: item.billing_mode,
      bill_unit: item.bill_unit,
      spec: item.spec,
      status: item.status === 'on_sale' ? 'off_sale' : 'on_sale',
      delivery_ready: !!item.delivery_ready,
    })
    notice.value = item.status === 'on_sale'
      ? '已下架。默认只显示在售，切到「已下架」可以重新上架。'
      : '已重新上架。切回「在售」就能看到。'
    await reload()
  } catch (e) {
    error.value = e.message
  }
}

function bundlePayload(item, overrides = {}) {
  return {
    name: overrides.name ?? item.name,
    status: overrides.status ?? item.status,
    bundle_type: item.bundle_type || 'standard',
    scenario_code: overrides.scenario_code ?? (item.scenario_code || 'general'),
    duration_months: Number(overrides.duration_months ?? item.duration_months) || 0,
    price_mode: item.price_mode || 'sum',
    items: (item.items || []).map((it) => ({
      sku_id: it.sku_id,
      quantity: String(it.quantity || '1'),
    })),
  }
}

async function placeComposeOrder() {
  const tenant_id = tenantId()
  if (!tenant_id) {
    previewError.value = '请选择要开通的租户。'
    return
  }
  submitting.value = true
  previewError.value = ''
  try {
    const body = { tenant_id }
    if (composeSameAsBundle.value && composeOrigin.value) body.bundle_id = composeOrigin.value.bundleId
    else {
      body.compose = true
      body.items = [composePick.compute, composePick.storage, composePick.network].map((sku_code) => ({ sku_code, quantity: '1' }))
    }
    const row = await api.createOrder(body)
    notice.value = `已创建 ${row.order_no}。请到订单里完成支付。`
    resetCompose()
    router.push('/orders')
  } catch (e) {
    previewError.value = e.message
  } finally {
    submitting.value = false
  }
}

async function toggleBundleShelf(item) {
  error.value = ''
  const next = item.status === 'on_sale' ? 'off_sale' : 'on_sale'
  try {
    await api.updateBundle(item.id, bundlePayload(item, { status: next }))
    notice.value = next === 'off_sale'
      ? '套餐已下架。默认只显示在售，切到「已下架」可以再上架。'
      : '套餐已重新上架。切回「在售」就能看到。'
    await reload()
  } catch (e) {
    error.value = e.message
  }
}

function specOf(item) {
  const s = item?.spec
  if (!s || typeof s !== 'object' || Array.isArray(s)) return {}
  return s
}

function listedModel(name) {
  if (!name || !targetsLoaded.value) return true
  return (targets.value.models || []).includes(name)
}

function listedPool(id) {
  if (!id || !targetsLoaded.value) return true
  return (targets.value.pools || []).some((p) => String(p.id) === String(id))
}

function bindingLabel(item) {
  const s = specOf(item)
  if (item.resource_type === 'token') {
    const model = s.public_model || s.model || (Array.isArray(s.models) ? s.models[0] : '')
    if (!model) return '还没关联模型'
    return listedModel(model) ? `模型 ${model}` : `模型 ${model}（路由未启用）`
  }
  if (item.resource_type === 'compute') {
    if (!s.pool_id) return '还没关联算力资源池'
    const model = s.model || s.public_model || ''
    const poolText = listedPool(s.pool_id) ? `资源池 #${s.pool_id}` : `资源池 #${s.pool_id}（未启用）`
    const cards = `${s.gpu_type || '资源池'} × ${s.gpu_count || 1}`
    const modelText = !model ? '' : listedModel(model) ? ` · 模型 ${model}` : ` · 模型 ${model}（路由未启用）`
    return `${poolText} · ${cards}${modelText}`
  }
  if (item.resource_type === 'storage') {
    if (!s.capacity_gb) return '还没填写存储容量'
    return `容量 ${s.capacity_gb} GB · 还可卖 ${s.stock ?? '—'}`
  }
  if (!s.bandwidth_mbps) return '还没填写带宽'
  return `带宽 ${s.bandwidth_mbps} Mbps · 还可卖 ${s.stock ?? '—'}`
}

function orderBlock(item) {
  if (!item || item.status !== 'on_sale') return ''
  if (!item.delivery_ready) return '还不能交付，暂时不能下单'
  const needsModel = item.resource_type === 'token' || item.resource_type === 'compute'
  if (needsModel && !targetsLoaded.value) return '正在核对已启用的模型'
  if (!bindingOk(item)) return '关联的模型或资源没启用，暂时不能下单'
  const blocked = []
  for (const hint of item.bind_hints || []) {
    if (hint.relation !== 'must_bind') continue
    const name = hint.target_name || hint.target_sku_code
    const target = items.value.find((x) => x.sku_code === hint.target_sku_code)
    if (!target) blocked.push(`「${name}」现在买不了`)
    else if (target.status !== 'on_sale') blocked.push(`「${name}」已下架`)
    else if (!target.delivery_ready) blocked.push(`「${name}」还不能交付`)
  }
  if (!blocked.length) return ''
  return `必须一起开通的${blocked.join('、')}，暂时不能下单`
}

function bundleBlock(item) {
  if (!item || item.status !== 'on_sale') return ''
  const problems = []
  for (const it of item.items || []) {
    const name = it.sku_name || it.sku_code
    const sku = skuByCode(it.sku_code)
    if (!sku) problems.push(`「${name}」不在可售商品里`)
    else if (sku.status !== 'on_sale') problems.push(`「${name}」已下架`)
    else if (!sku.delivery_ready) problems.push(`「${name}」还不能交付`)
    else {
      const block = orderBlock(sku)
      if (block) problems.push(`「${name}」${block}`)
    }
  }
  return problems.slice(0, 2).join('；')
}

function bindingOk(item) {
  if (item.status !== 'on_sale') return true
  const s = specOf(item)
  if (item.resource_type === 'token') {
    const model = s.public_model || s.model || (Array.isArray(s.models) ? s.models[0] : '')
    return !!model && listedModel(model)
  }
  if (item.resource_type === 'compute') {
    const model = s.model || s.public_model
    return !!s.pool_id && listedPool(s.pool_id) && !!model && listedModel(model) && Number(s.gpu_count) > 0
  }
  if (item.resource_type === 'storage') return Number(s.capacity_gb) > 0 && s.stock != null
  if (item.resource_type === 'network') return Number(s.bandwidth_mbps) > 0 && s.stock != null
  return true
}

function startCreate() {
  error.value = ''
  notice.value = ''
  bundleEditing.value = false
  if (view.value === 'bundle') setView('all')
  form.value = emptyForm()
  skuEditing.value = true
  loadTargets()
  scrollEditor()
}

function startEdit(item) {
  const s = specOf(item)
  error.value = ''
  notice.value = ''
  bundleEditing.value = false
  form.value = {
    ...emptyForm(),
    id: item.id,
    sku_code: item.sku_code,
    name: item.name,
    resource_type: item.resource_type,
    billing_mode: item.billing_mode,
    bill_unit: item.bill_unit || defaultBillUnit(item.resource_type, item.billing_mode),
    delivery_mode: item.resource_type === 'token' ? 'entitlement' : 'provisioned',
    status: item.status,
    audience: item.audience || 'all',
    delivery_ready: item.delivery_ready !== false,
    public_model: s.public_model || s.model || (Array.isArray(s.models) ? s.models[0] : '') || '',
    pool_id: s.pool_id ? String(s.pool_id) : '',
    gpu_count: s.gpu_count || 1,
    capacity_gb: s.capacity_gb || 100,
    bandwidth_mbps: s.bandwidth_mbps || 1000,
    stock: s.stock == null ? 50 : Number(s.stock),
    enforce_models: !!s.enforce_models,
    lockShape: !!(item.refs && (item.refs.orders || item.refs.instances)),
  }
  skuEditing.value = true
  loadTargets()
  scrollEditor()
}

function startCreateBundle() {
  error.value = ''
  notice.value = ''
  skuEditing.value = false
  const preferred = activeScenarios.value.find((sc) => sc.code === 'inference') || activeScenarios.value[0]
  Object.assign(bundleForm, {
    id: 0,
    name: '',
    status: 'on_sale',
    duration_months: '',
    sku_ids: [],
    scenario_code: preferred?.code || 'general',
    bundle_type: 'standard',
  })
  setView('bundle')
  bundleEditing.value = true
  scrollEditor()
}

function startEditBundle(item) {
  error.value = ''
  notice.value = ''
  skuEditing.value = false
  Object.assign(bundleForm, {
    id: item.id,
    name: item.name,
    status: item.status || 'on_sale',
    duration_months: item.duration_months || '',
    sku_ids: (item.items || []).map((it) => it.sku_id).filter(Boolean),
    scenario_code: item.scenario_code || 'general',
    bundle_type: item.bundle_type || 'standard',
  })
  bundleEditing.value = true
  scrollEditor()
}

function onTypeChange() {
  if (form.value.resource_type === 'token') {
    form.value.billing_mode = 'metered'
    form.value.delivery_mode = 'entitlement'
    form.value.delivery_ready = true
  } else if (form.value.resource_type === 'compute') {
    form.value.billing_mode = 'metered'
    form.value.delivery_mode = 'provisioned'
    form.value.delivery_ready = true
  } else {
    form.value.billing_mode = 'subscription'
    form.value.delivery_mode = 'provisioned'
    if (!form.value.id) form.value.delivery_ready = false
  }
  onBillChange()
}

function onBillChange() {
  const choices = unitChoices.value.map((u) => u.value)
  if (!choices.includes(form.value.bill_unit)) {
    form.value.bill_unit = defaultBillUnit(form.value.resource_type, form.value.billing_mode)
  }
}

function buildSpec() {
  const f = form.value
  const selling = f.status === 'on_sale'
  if (f.resource_type === 'token') {
    if (selling && !f.public_model) throw new Error('请选择已启用路由上的模型')
    if (!f.public_model) return {}
    const spec = { public_model: f.public_model, model: f.public_model, models: [f.public_model] }
    if (f.enforce_models) spec.enforce_models = true
    return spec
  }
  if (f.resource_type === 'compute') {
    if (selling && !f.pool_id) throw new Error('请选择启用中的算力资源池')
    if (selling && !f.public_model) throw new Error('请选择开通实例时使用的模型')
    if (selling && (!Number.isInteger(Number(f.gpu_count)) || Number(f.gpu_count) < 1)) {
      throw new Error('GPU 数量必须是大于 0 的整数')
    }
    const pool = (targets.value.pools || []).find((p) => String(p.id) === String(f.pool_id))
    const spec = {}
    if (f.pool_id) spec.pool_id = Number(f.pool_id)
    if (Number(f.gpu_count) > 0) spec.gpu_count = Number(f.gpu_count)
    if (pool?.gpu_type) spec.gpu_type = pool.gpu_type
    if (f.public_model) {
      spec.model = f.public_model
      spec.public_model = f.public_model
    }
    return spec
  }
  if (f.resource_type === 'storage') {
    if (selling && !(Number(f.capacity_gb) > 0)) throw new Error('请填写大于 0 的存储容量')
    if (selling && (f.stock == null || Number(f.stock) < 0)) throw new Error('请填写大于等于 0 的可售数量')
    return { capacity_gb: Number(f.capacity_gb) || 0, stock: Number(f.stock) || 0 }
  }
  if (selling && !(Number(f.bandwidth_mbps) > 0)) throw new Error('请填写大于 0 的带宽')
  if (selling && (f.stock == null || Number(f.stock) < 0)) throw new Error('请填写大于等于 0 的可售数量')
  return { bandwidth_mbps: Number(f.bandwidth_mbps) || 0, stock: Number(f.stock) || 0 }
}

async function loadTargets() {
  try {
    const data = await api.catalogTargets()
    targets.value = { models: data.models || [], pools: data.pools || [] }
    targetsLoaded.value = true
  } catch (e) {
    targets.value = { models: [], pools: [] }
    targetsLoaded.value = false
    if (!error.value) error.value = e.message
  }
}

async function saveSku() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const body = {
      sku_code: form.value.sku_code,
      name: form.value.name,
      resource_type: form.value.resource_type,
      delivery_mode: form.value.resource_type === 'token' ? 'entitlement' : 'provisioned',
      billing_mode: form.value.billing_mode,
      bill_unit: form.value.bill_unit,
      status: form.value.status,
      audience: form.value.audience || 'all',
      delivery_ready: !!form.value.delivery_ready,
      spec: buildSpec(),
    }
    if (form.value.id) {
      await api.updateSKU(form.value.id, body)
      notice.value = '单品已保存。在售商品会按模型、资源池或容量规格开通。'
    } else {
      await api.createSKU(body)
      notice.value = '单品已上架。这里显示的是已按同一编码发布的价格。'
    }
    skuEditing.value = false
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function saveBundle() {
  if (!bundleForm.sku_ids.length) {
    error.value = '请至少勾选一件商品。'
    return
  }
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const body = {
      name: bundleForm.name,
      status: bundleForm.status,
      scenario_code: bundleForm.scenario_code || 'general',
      duration_months: Number(bundleForm.duration_months) || 0,
      items: bundleForm.sku_ids.map((id) => ({ sku_id: id, quantity: '1' })),
    }
    if (bundleForm.id) {
      const current = bundles.value.find((item) => item.id === bundleForm.id)
      body.bundle_type = current?.bundle_type || 'standard'
      body.price_mode = current?.price_mode || 'sum'
      await api.updateBundle(bundleForm.id, body)
      notice.value = '套餐已更新。'
    } else {
      await api.createBundle(body)
      notice.value = '套餐已保存。在售之后，客户可以在这里直接选这套。'
    }
    bundleEditing.value = false
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function saveScenario() {
  const code = scenarioDraft.code.trim()
  if (!/^[a-z][a-z0-9-]{0,31}$/.test(code)) {
    error.value = '场景编码需以小写字母开头，只能含小写字母、数字或连字符，且不超过 32 位。'
    return
  }
  if (!scenarioDraft.name.trim()) {
    error.value = '请填写场景名称。'
    return
  }
  scenarioSaving.value = true
  error.value = ''
  try {
    const row = await api.createBundleScenario({
      code,
      name: scenarioDraft.name.trim(),
      summary: scenarioDraft.summary.trim(),
      required_types: scenarioDraft.required_types.slice(),
      sort: scenarios.value.length + 1,
      status: 'active',
    })
    scenarioCreating.value = false
    scenarioDraft.code = ''
    scenarioDraft.name = ''
    scenarioDraft.summary = ''
    scenarioDraft.required_types = []
    await reload()
    bundleForm.scenario_code = row.code || code
    notice.value = '场景已保存，可以选进套餐。'
  } catch (e) {
    error.value = e.message
  } finally {
    scenarioSaving.value = false
  }
}

async function remove(item) {
  if (!confirm(`删除「${item.name}」？历史订单仍保留商品编码。还没释放的资源，先到「我的资源」释放。`)) return
  error.value = ''
  notice.value = ''
  try {
    await api.deleteSKU(item.id)
    notice.value = '已删除'
    await reload()
  } catch (e) {
    error.value = e.message
  }
}

function onKey(ev) {
  if (ev.key === 'Escape' && checkout.value) checkout.value = null
}

watch(() => route.query.view, (v) => {
  const next = normalizeView(v)
  if (next !== view.value) view.value = next
})

watch(composeStep, (step) => {
  if (view.value === 'compose' && step === 3) loadComposePreview()
})

onMounted(async () => {
  window.addEventListener('keydown', onKey)
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  await Promise.all([reload(), loadTargets()])
})

onUnmounted(() => {
  window.removeEventListener('keydown', onKey)
})
</script>
