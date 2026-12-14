<template>
  <section class="card ac-page">
    <div v-if="error" class="alert err">{{ error }}</div>

    <div class="ac-charts">
      <article v-if="showAccounts" class="ac-chart" :class="{ on: section === 'accounts' }" tabindex="0" role="button" @click="openSection('accounts', true)" @keydown.enter="openSection('accounts', true)">
        <div class="ac-chart-head">
          <span>账号</span>
          <strong>{{ members.length }}</strong>
        </div>
        <p class="ac-chart-sub">本月请求 {{ monthRequests.toLocaleString('zh-CN') }} · 本月 tokens {{ monthTokens.toLocaleString('zh-CN') }} · 启用 {{ activeMembers }}</p>
        <div class="ac-donut-row">
          <div class="ac-donut-wrap">
            <svg viewBox="0 0 120 120" aria-hidden="true">
              <circle class="ac-ring-track" cx="60" cy="60" r="46" />
              <circle
                v-for="slice in roleSlices"
                :key="slice.code"
                class="ac-ring"
                cx="60"
                cy="60"
                r="46"
                :stroke="slice.color"
                :stroke-dasharray="slice.dash"
                :stroke-dashoffset="slice.offset"
                transform="rotate(-90 60 60)"
              />
            </svg>
            <div class="ac-donut-center">
              <strong>{{ members.length }}</strong>
              <span>人</span>
            </div>
          </div>
          <ul v-if="roleSlices.length" class="ac-legend">
            <li v-for="slice in roleSlices" :key="slice.code">
              <i :style="{ background: slice.color }"></i>
              <span>{{ slice.label }}</span>
              <b>{{ slice.n }}</b>
            </li>
          </ul>
          <p v-else class="muted tiny">还没有账号</p>
        </div>
      </article>

      <article v-if="showQuotas" class="ac-chart" :class="{ on: section === 'quotas' }" tabindex="0" role="button" @click="openSection('quotas', true)" @keydown.enter="openSection('quotas', true)">
        <div class="ac-chart-head">
          <span>配额</span>
          <strong>{{ quotas.length }}</strong>
        </div>
        <p class="ac-chart-sub">启用 {{ enabledQuotas }} 条 · 自然月请求次数</p>
        <div v-if="quotaBars.length" class="ac-bars">
          <div v-for="bar in quotaBars" :key="bar.id" class="ac-bar">
            <div class="ac-bar-top">
              <span>{{ bar.title }}</span>
              <span class="mono">{{ bar.value }}</span>
            </div>
            <div class="ac-track"><span :style="{ width: bar.pct + '%' }" :class="{ off: bar.off }"></span></div>
            <div class="ac-bar-meta">{{ bar.meta }}</div>
          </div>
          <p v-if="quotas.length > quotaBars.length" class="ac-more">还有 {{ quotas.length - quotaBars.length }} 条，点此查看</p>
        </div>
        <p v-else class="muted tiny">还没有配额。未配置的租户不会被拦住。</p>
      </article>

      <article v-if="showBudgets" class="ac-chart" :class="{ on: section === 'budgets' }" tabindex="0" role="button" @click="openSection('budgets', true)" @keydown.enter="openSection('budgets', true)">
        <div class="ac-chart-head">
          <span>消费预算</span>
          <strong>{{ budgets.length }}</strong>
        </div>
        <p class="ac-chart-sub">本月已用 {{ money(spentTotal) }} · 启用 {{ enabledBudgets }} 条</p>
        <div v-if="budgetBars.length" class="ac-bars">
          <div v-for="bar in budgetBars" :key="bar.id" class="ac-bar">
            <div class="ac-bar-top">
              <span>{{ bar.title }}</span>
              <span class="mono">{{ bar.pctLabel }}</span>
            </div>
            <div class="ac-track"><span :style="{ width: bar.width + '%' }" :class="bar.tone"></span></div>
            <div class="ac-bar-meta">{{ bar.meta }} · 已用 {{ money(bar.spent) }} / {{ money(bar.limit) }}</div>
          </div>
          <p v-if="budgets.length > budgetBars.length" class="ac-more">还有 {{ budgets.length - budgetBars.length }} 条，点此查看</p>
        </div>
        <p v-else class="muted tiny">还没有消费预算。未配置时不会按金额拦请求。</p>
      </article>
    </div>

    <div id="ac-tabs" class="asset-tabs" role="tablist">
      <button v-if="showAccounts" type="button" role="tab" :aria-selected="section === 'accounts'" :class="{ on: section === 'accounts' }" @click="openSection('accounts')">账号</button>
      <button v-if="showUsage" type="button" role="tab" :aria-selected="section === 'usage'" :class="{ on: section === 'usage' }" @click="openSection('usage')">用量</button>
      <button v-if="showQuotas" type="button" role="tab" :aria-selected="section === 'quotas'" :class="{ on: section === 'quotas' }" @click="openSection('quotas')">配额</button>
      <button v-if="showBudgets" type="button" role="tab" :aria-selected="section === 'budgets'" :class="{ on: section === 'budgets' }" @click="openSection('budgets')">消费预算</button>
    </div>
    <p v-if="!section" class="muted">当前登录范围看不到账号、用量、配额或消费预算。</p>

    <div v-if="section === 'accounts'" role="tabpanel">
      <div class="toolbar">
        <Can cap="member.write">
          <button class="btn" type="button" @click="inviteTrack.openFresh(() => { invitePhone = '' })">邀请员工</button>
          <button class="btn secondary" type="button" @click="memberTrack.openFresh(() => { subName = ''; subPhone = '' })">为还没有账号的员工创建</button>
          <button class="btn secondary" type="button" @click="domainTrack.openFresh(() => { domain = ''; domainToken = '' })">登记邮箱域</button>
        </Can>
      </div>
      <DraftFormModal
        :track="memberTrack"
        :open="showCreate"
        title="创建子账号"
        subtitle="初始密码固定为 123456，用量和账单记在本主账号上。"
        label="子账号"
        :dirty="memberDirty"
        :resumed="formResumed"
      >
      <form class="inset-form field-stack" @submit.prevent="createSub">
        <div>
          <label>显示名</label>
          <input v-model="subName" required maxlength="128" placeholder="例如 财务-林夏" />
        </div>
        <div>
          <label>登录手机号</label>
          <input v-model="subPhone" required inputmode="numeric" autocomplete="tel" placeholder="11 位手机号" />
        </div>
        <p class="muted tiny">初始密码固定为 123456，由员工在客户门户用手机号和密码登录后自行修改。用量和账单记在本主账号上。</p>
        <div class="actions" style="margin-top:14px;">
          <button class="btn secondary" type="button" @click="memberTrack.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving">创建</button>
        </div>
      </form>
      </DraftFormModal>
      <DraftFormModal
        :track="inviteTrack"
        :open="showInvite"
        title="邀请员工"
        subtitle="只发给已经注册并留有手机号的门户账号，对方在通知里选择是否加入。"
        label="邀请"
        :dirty="inviteDirty"
        :resumed="formResumed"
      >
      <form class="inset-form field-stack" @submit.prevent="invite">
        <div>
          <label>手机号</label>
          <input v-model="invitePhone" required inputmode="numeric" autocomplete="tel" placeholder="已注册的 11 位手机号" />
        </div>
        <p class="muted tiny">只发给已经注册并留有手机号的门户账号。对方在通知里选择是否加入。</p>
        <div class="actions" style="margin-top:14px;">
          <button class="btn secondary" type="button" @click="inviteTrack.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving">发送邀请</button>
        </div>
      </form>
      </DraftFormModal>
      <DraftFormModal
        :track="domainTrack"
        :open="showDomain"
        title="登记邮箱域"
        subtitle="登记并验证企业邮箱域后，成员才能绑定该域下的邮箱。"
        label="邮箱域"
        :dirty="domainDirty"
        :resumed="formResumed"
      >
      <form class="inset-form field-stack" @submit.prevent="addDomain">
        <div>
          <label>企业邮箱域</label>
          <input v-model="domain" required placeholder="example.com" />
        </div>
        <div v-if="domainToken">
          <label>验证码</label>
          <input v-model="domainToken" required />
        </div>
        <div class="actions">
          <button class="btn secondary" type="button" @click="domainTrack.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving">{{ domainToken ? '验证域名' : '登记' }}</button>
        </div>
      </form>
      </DraftFormModal>
      <h2 class="section-label">邮箱域</h2>
      <table class="data">
        <thead><tr><th>域名</th><th>状态</th></tr></thead>
        <tbody>
          <tr v-for="d in domains" :key="d.id">
            <td class="mono">{{ d.domain }}</td>
            <td>{{ d.status === 'verified' ? '已验证' : '待验证' }}</td>
          </tr>
          <tr v-if="!domains.length"><td colspan="2" class="muted">还没有邮箱域</td></tr>
        </tbody>
      </table>
      <h2 class="section-label">待处理邀请</h2>
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>对象</th><th>到期</th><th v-if="canMemberWrite">操作</th></tr></thead>
          <tbody>
            <tr v-for="item in invites" :key="item.id">
              <td>{{ inviteLabel(item) }}</td>
              <td class="muted">{{ formatWhen(item.expire_at) }}</td>
              <td v-if="canMemberWrite"><button class="btn link" type="button" @click="revokeInvite(item)">撤销</button></td>
            </tr>
            <tr v-if="!invites.length"><td :colspan="canMemberWrite ? 3 : 2" class="muted">没有未使用的邀请</td></tr>
          </tbody>
        </table>
      </div>
      <h2 class="section-label">账号</h2>
      <DraftFormModal
        :track="memberBudgetTrack"
        :open="!!budgetTarget"
        :title="`设置月上限 · ${budgetTarget?.display_name || budgetTarget?.phone || budgetTarget?.email || ''}`"
        subtitle="自然月，钱仍从本租户钱包扣；保存后这条上限为启用。"
        label="成员上限"
        :dirty="memberBudgetDirty"
        :resumed="formResumed"
        wide
      >
      <form class="inset-form member-budget" @submit.prevent="saveMemberBudget">
        <p v-if="!budgetTarget.live_keys" class="muted tiny">上限要等 Key 分配到此成员后才生效。未绑定持有人的调用不计入这个上限。</p>
        <div class="grid2">
          <div>
            <label>每月金额上限</label>
            <input v-model="budgetLimit" required inputmode="decimal" placeholder="例如 1000.00" />
          </div>
          <div>
            <label>超限动作</label>
            <select v-model="budgetAction">
              <option value="deny">拒绝请求</option>
              <option value="warn">仅告警</option>
            </select>
          </div>
        </div>
        <p class="muted tiny">自然月，钱仍从本租户钱包扣。保存后这条上限为启用。</p>
        <div class="actions">
          <button class="btn secondary" type="button" @click="memberBudgetTrack.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving">保存上限</button>
        </div>
      </form>
      </DraftFormModal>
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr>
              <th>手机号</th>
              <th>企业邮箱</th>
              <th>账号</th>
              <th>绑定</th>
              <th>本月额度</th>
              <th v-if="canMemberWrite || canBudget">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="m in members" :key="m.user_id">
              <td>
                <div class="mono">{{ m.phone || '—' }}</div>
                <div v-if="m.display_name" class="muted tiny">{{ m.display_name }}</div>
                <div v-if="m.must_change_password || m.frozen_keys" class="member-flags">
                  <span v-if="m.must_change_password" class="badge warn">待改密</span>
                  <span v-if="m.frozen_keys" class="badge tone-frozen">{{ m.frozen_keys }} 把 Key 已冻结</span>
                </div>
              </td>
              <td>{{ m.email || '未绑定' }}</td>
              <td>{{ accountKindLabel(m.account_kind, m.role_code) }}</td>
              <td>{{ statusText(m.status) }}</td>
              <td>
                <div class="member-quota">
                  <div class="quota-line">
                    <span>本月请求</span>
                    <button v-if="showUsage" class="btn link mono" type="button" @click="openMemberUsage(m.user_id)">{{ m.month_requests || 0 }}</button>
                    <span v-else class="mono">{{ m.month_requests || 0 }}</span>
                  </div>
                  <div class="quota-line">
                    <span>本月 tokens</span>
                    <button v-if="showUsage" class="btn link mono" type="button" @click="openMemberUsage(m.user_id)">{{ m.month_tokens || 0 }}</button>
                    <span v-else class="mono">{{ m.month_tokens || 0 }}</span>
                  </div>
                  <div class="quota-line">
                    <span>已计入</span>
                    <span v-if="m.budget_id" class="mono">{{ money(m.budget_spent) }}</span>
                    <span v-else class="muted">未设上限</span>
                  </div>
                  <template v-if="m.budget_id">
                    <div class="quota-line"><span>上限</span><strong class="mono">{{ money(m.budget_limit) }}</strong></div>
                    <div class="member-flags">
                      <span class="badge" :class="m.budget_action === 'warn' ? 'warn' : 'off'">{{ m.budget_action === 'warn' ? '告警' : '拒绝' }}</span>
                      <span class="badge" :class="m.budget_status === 'enabled' ? 'on' : 'off'">{{ m.budget_status === 'enabled' ? '启用' : '停用' }}</span>
                      <span v-if="!m.live_keys" class="badge warn">未分配 Key</span>
                    </div>
                  </template>
                </div>
              </td>
              <td v-if="canMemberWrite || canBudget" class="member-actions">
                <button v-if="canBudget" class="btn link" type="button" @click="openMemberBudget(m)">设置上限</button>
                <template v-if="canMemberWrite && m.account_kind === 'sub' && m.user_id !== selfId">
                  <button v-if="m.status !== 'active'" class="btn link" type="button" @click="setStatus(m, 'active')">启用</button>
                  <button v-if="m.status === 'active'" class="btn link" type="button" @click="setStatus(m, 'disabled')">停用</button>
                  <button v-if="m.must_change_password" class="btn link" type="button" @click="removeSub(m)">删除</button>
                </template>
              </td>
            </tr>
            <tr v-if="!members.length"><td :colspan="canMemberWrite || canBudget ? 6 : 5" class="muted">还没有账号</td></tr>
          </tbody>
        </table>
      </div>
    </div>

    <div v-if="section === 'quotas'" role="tabpanel">
      <div class="toolbar">
        <Can cap="quota.write">
          <button class="btn" type="button" @click="startQuotaCreate">新建配额</button>
        </Can>
      </div>
      <DraftFormModal
        :track="quotaTrack"
        :open="quotaEditing"
        :title="quotaForm.id ? '编辑配额' : '新建配额'"
        subtitle="周期固定为自然月；API Key 未配置时沿用租户额度。"
        label="配额"
        wide
        :dirty="quotaDirty"
        :resumed="formResumed"
      >
      <form class="inset-form" @submit.prevent="saveQuota">
        <div class="grid2">
          <div>
            <label>维度</label>
            <select v-model="quotaForm.scope" :disabled="!!quotaForm.id" @change="onQuotaScopeChange">
              <option value="tenant">租户月额度</option>
              <option value="token">API Key 月额度</option>
            </select>
          </div>
          <div v-if="quotaForm.scope === 'tenant'">
            <label>租户</label>
            <TenantSelect v-model="quotaForm.scope_id" :tenants="tenants" required number placeholder="请选择租户" />
          </div>
          <div v-else>
            <label>API Key</label>
            <SearchSelect v-model="quotaForm.scope_id" :options="tokenSelectOptions" required number placeholder="请选择 API Key" search-placeholder="搜索 API Key" />
          </div>
          <div>
            <label>每月请求上限</label>
            <input v-model.number="quotaForm.limit_value" type="number" min="1" required placeholder="例如 10000" />
          </div>
          <div>
            <label>状态</label>
            <select v-model="quotaForm.status">
              <option value="enabled">启用</option>
              <option value="disabled">停用</option>
            </select>
          </div>
        </div>
        <p class="muted" style="margin: 10px 0 0; font-size: 13px;">周期固定为自然月。API Key 未配置时沿用租户额度。</p>
        <div class="actions" style="margin-top: 14px;">
          <button class="btn secondary" type="button" @click="quotaTrack.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving">保存</button>
        </div>
      </form>
      </DraftFormModal>
      <table>
        <thead>
          <tr>
            <th>维度</th>
            <th>对象</th>
            <th>周期</th>
            <th>上限（次）</th>
            <th>状态</th>
            <th v-if="canQuotaWrite">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="quotas.length === 0">
            <td :colspan="canQuotaWrite ? 6 : 5" class="muted">还没有配额。未配置的租户不会被拦住。</td>
          </tr>
          <tr v-for="item in quotas" :key="item.id">
            <td>{{ item.scope === 'token' ? 'API Key' : '租户' }}</td>
            <td>{{ item.scope_name || ('#' + item.scope_id) }}</td>
            <td>自然月</td>
            <td class="mono">{{ item.limit_value }}</td>
            <td><span class="badge" :class="item.status === 'enabled' ? 'on' : 'off'">{{ item.status === 'enabled' ? '启用' : '停用' }}</span></td>
            <td v-if="canQuotaWrite">
              <button class="btn link" type="button" @click="startQuotaEdit(item)">编辑</button>
              <button class="btn link" type="button" @click="removeQuota(item)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-if="section === 'budgets'" role="tabpanel">
      <div class="toolbar">
        <Can cap="budget.write">
          <button class="btn" type="button" @click="startBudgetCreate">新建预算</button>
        </Can>
      </div>
      <DraftFormModal
        :track="budgetTrack"
        :open="budgetEditing"
        :title="budgetForm.id ? '编辑消费预算' : '新建消费预算'"
        subtitle="扣费仍走租户账户，预算只卡 Key、成员或租户的当月花费。"
        label="预算"
        wide
        :dirty="budgetDirty"
        :resumed="formResumed"
      >
      <form class="inset-form" @submit.prevent="saveBudget">
        <div class="grid2">
          <div>
            <label>维度</label>
            <select v-model="budgetForm.scope" :disabled="!!budgetForm.id" @change="onBudgetScopeChange">
              <option value="tenant">租户月额度</option>
              <option value="token">API Key 月额度</option>
              <option value="member">成员月额度</option>
            </select>
          </div>
          <div v-if="budgetForm.scope === 'tenant'">
            <label>租户</label>
            <TenantSelect v-model="budgetForm.scope_id" :tenants="tenants" required number placeholder="请选择租户" />
          </div>
          <div v-else-if="budgetForm.scope === 'token'">
            <label>API Key</label>
            <SearchSelect v-model="budgetForm.scope_id" :options="tokenSelectOptions" required number placeholder="请选择 API Key" search-placeholder="搜索 API Key" />
          </div>
          <div v-else>
            <label>成员</label>
            <SearchSelect v-model="budgetForm.scope_id" :options="memberSelectOptions" required number placeholder="请选择成员" search-placeholder="搜索成员" />
          </div>
          <div v-if="budgetForm.scope !== 'tenant' && canPickTenant">
            <label>所属租户</label>
            <TenantSelect v-model="budgetForm.tenant_id" :tenants="tenants" required number placeholder="请选择租户" />
          </div>
          <div>
            <label>每月金额上限</label>
            <input v-model="budgetForm.limit_amount" type="text" required placeholder="例如 1000.00" />
          </div>
          <div>
            <label>超限动作</label>
            <select v-model="budgetForm.action">
              <option value="deny">拒绝请求</option>
              <option value="warn">仅告警</option>
            </select>
          </div>
          <div>
            <label>状态</label>
            <select v-model="budgetForm.status">
              <option value="enabled">启用</option>
              <option value="disabled">停用</option>
            </select>
          </div>
        </div>
        <p class="muted" style="margin: 10px 0 0; font-size: 13px;">周期固定为自然月。扣费仍走租户账户，预算只卡 Key、成员或租户的当月花费。</p>
        <div class="actions" style="margin-top: 14px;">
          <button class="btn secondary" type="button" @click="budgetTrack.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving">保存</button>
        </div>
      </form>
      </DraftFormModal>
      <table>
        <thead>
          <tr>
            <th>维度</th>
            <th>对象</th>
            <th>周期</th>
            <th>上限</th>
            <th>本月已用</th>
            <th>动作</th>
            <th>状态</th>
            <th v-if="canBudget">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="budgets.length === 0">
            <td :colspan="canBudget ? 8 : 7" class="muted">还没有消费预算。未配置时不会按金额拦请求。</td>
          </tr>
          <tr v-for="item in budgets" :key="item.id">
            <td>{{ scopeLabel(item) }}</td>
            <td>{{ item.scope_name || ('#' + item.scope_id) }}</td>
            <td>自然月</td>
            <td class="mono">{{ item.limit_amount }}</td>
            <td class="mono">{{ item.spent || '0.00000000' }}</td>
            <td>{{ item.action === 'warn' ? '告警' : '拒绝' }}</td>
            <td><span class="badge" :class="item.status === 'enabled' ? 'on' : 'off'">{{ item.status === 'enabled' ? '启用' : '停用' }}</span></td>
            <td v-if="canBudget">
              <button class="btn link" type="button" @click="startBudgetEdit(item)">编辑</button>
              <button class="btn link" type="button" @click="removeBudget(item)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-if="section === 'usage'" role="tabpanel">
      <Usage :hide-summary="showAccounts" />
    </div>

    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import TenantSelect from '../components/TenantSelect.vue'
import SearchSelect from '../components/SearchSelect.vue'
import { tokenOptions } from '../select-options'
import { accountKindLabel, portalRoleLabel } from '../role-hints'
import Usage from './Usage.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useConfirm } from '../composables/useConfirm'
import { useDraftPage } from '../composables/formDraft'
import { useToast } from '../composables/useToast'

const { ask: askConfirm } = useConfirm()
const toast = useToast()

const RING = 2 * Math.PI * 46
const route = useRoute()
const router = useRouter()

const members = ref([])
const domains = ref([])
const invites = ref([])
const quotas = ref([])
const budgets = ref([])
const tenants = ref([])
const tokens = ref([])
const error = ref('')
const saving = ref(false)
const section = ref('')
const showCreate = ref(false)
const showInvite = ref(false)
const showDomain = ref(false)
const subName = ref('')
const subPhone = ref('')
const invitePhone = ref('')
const domain = ref('')
const domainToken = ref('')
const budgetTarget = ref(null)
const budgetLimit = ref('1000')
const budgetAction = ref('deny')
const quotaEditing = ref(false)
const budgetEditing = ref(false)
const quotaForm = reactive(emptyQuota())
const budgetForm = reactive(emptyBudget())

const pageDraft = useDraftPage('account-center')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const memberTrack = pageDraft.track({
  kind: 'member',
  open: showCreate,
  slot: () => 'member:new',
  payload: () => ({ subName: subName.value, subPhone: subPhone.value }),
  title: () => '创建子账号',
  hint: () => subName.value || subPhone.value,
  apply(payload) {
    subName.value = payload.subName || ''
    subPhone.value = payload.subPhone || ''
  },
})
const memberDirty = memberTrack.dirty
const inviteTrack = pageDraft.track({
  kind: 'invite',
  open: showInvite,
  slot: () => 'invite:new',
  payload: () => ({ invitePhone: invitePhone.value }),
  title: () => '邀请员工',
  hint: () => invitePhone.value,
  apply(payload) {
    invitePhone.value = payload.invitePhone || ''
  },
})
const inviteDirty = inviteTrack.dirty
const domainTrack = pageDraft.track({
  kind: 'domain',
  open: showDomain,
  slot: () => 'domain:new',
  payload: () => ({ domain: domain.value, domainToken: domainToken.value }),
  title: () => '登记邮箱域',
  hint: () => domain.value,
  apply(payload) {
    domain.value = payload.domain || ''
    domainToken.value = payload.domainToken || ''
  },
})
const domainDirty = domainTrack.dirty
const memberBudgetTrack = pageDraft.track({
  kind: 'member-budget',
  isOpen: () => !!budgetTarget.value,
  setOpen(on) {
    if (!on) budgetTarget.value = null
  },
  slot: () => `member-budget:${budgetTarget.value?.user_id || 'new'}`,
  payload: () => ({
    user_id: budgetTarget.value?.user_id,
    budgetLimit: budgetLimit.value,
    budgetAction: budgetAction.value,
  }),
  title: () => `设置月上限 · ${budgetTarget.value?.display_name || budgetTarget.value?.phone || budgetTarget.value?.email || ''}`,
  hint: () => budgetTarget.value?.phone || budgetTarget.value?.display_name || '',
  apply(payload) {
    const row = members.value.find((m) => m.user_id === payload.user_id)
    if (row) budgetTarget.value = row
    budgetLimit.value = payload.budgetLimit != null ? String(payload.budgetLimit) : '1000'
    budgetAction.value = payload.budgetAction === 'warn' ? 'warn' : 'deny'
  },
})
const memberBudgetDirty = memberBudgetTrack.dirty
const quotaTrack = pageDraft.track({
  kind: 'quota',
  open: quotaEditing,
  slot: () => (quotaForm.id ? `quota:${quotaForm.id}` : 'quota:new'),
  payload: () => ({
    id: quotaForm.id,
    scope: quotaForm.scope,
    scope_id: quotaForm.scope_id,
    limit_value: quotaForm.limit_value,
    status: quotaForm.status,
  }),
  title: () => (quotaForm.id ? '编辑配额' : '新建配额'),
  hint: () => String(quotaForm.limit_value || ''),
  apply(payload) {
    Object.assign(quotaForm, emptyQuota(), payload)
  },
})
const quotaDirty = quotaTrack.dirty
const budgetTrack = pageDraft.track({
  kind: 'budget',
  open: budgetEditing,
  slot: () => (budgetForm.id ? `budget:${budgetForm.id}` : 'budget:new'),
  payload: () => ({
    id: budgetForm.id,
    scope: budgetForm.scope,
    scope_id: budgetForm.scope_id,
    tenant_id: budgetForm.tenant_id,
    limit_amount: budgetForm.limit_amount,
    action: budgetForm.action,
    status: budgetForm.status,
  }),
  title: () => (budgetForm.id ? '编辑消费预算' : '新建消费预算'),
  hint: () => String(budgetForm.limit_amount || ''),
  apply(payload) {
    Object.assign(budgetForm, emptyBudget(), payload)
  },
})
const budgetDirty = budgetTrack.dirty

const portal = computed(() => session.data_scope?.type === 'tenant')
const showAccounts = computed(() => portal.value && hasCap('member.read'))
const showUsage = computed(() => hasCap('usage.read'))
const showQuotas = computed(() => hasCap('quota.read'))
const showBudgets = computed(() => portal.value && hasCap('budget.read'))
const canMemberWrite = computed(() => hasCap('member.write'))
const canQuotaWrite = computed(() => hasCap('quota.write'))
const canBudget = computed(() => hasCap('budget.write'))
const canPickTenant = computed(() => hasCap('tenant.read') && !portal.value)
const selfId = computed(() => session.user?.id || 0)
const tokenSelectOptions = computed(() => tokenOptions(tokens.value))
const memberSelectOptions = computed(() => (members.value || []).map((m) => {
  const name = m.display_name || m.phone || m.email || m.name || `用户 #${m.user_id || m.id}`
  const role = portalRoleLabel(m.role_code)
  return {
    value: m.user_id || m.id,
    label: role ? `${name} · ${role}` : name,
    search: `${m.user_id || m.id} ${name} ${role} ${m.phone || ''} ${m.email || ''}`,
  }
}))
const activeMembers = computed(() => members.value.filter((m) => m.status === 'active').length)
const monthTokens = computed(() => members.value.reduce((sum, m) => sum + Number(m.month_tokens || 0), 0))
const monthRequests = computed(() => members.value.reduce((sum, m) => sum + Number(m.month_requests || 0), 0))
const enabledQuotas = computed(() => quotas.value.filter((q) => q.status === 'enabled').length)
const enabledBudgets = computed(() => budgets.value.filter((b) => b.status === 'enabled').length)
const spentTotal = computed(() => budgets.value.reduce((sum, b) => sum + (Number(b.spent) || 0), 0))

const roleSlices = computed(() => {
  const counts = new Map()
  for (const m of members.value) {
    const code = m.role_code || 'other'
    counts.set(code, (counts.get(code) || 0) + 1)
  }
  const order = ['tenant_admin', 'tenant_user', 'individual']
  const colors = { tenant_admin: '#6d4aff', tenant_user: '#2f7d6d', individual: '#c4a15a', other: '#8b93a7' }
  const codes = [...counts.keys()].sort((a, b) => {
    const ia = order.indexOf(a)
    const ib = order.indexOf(b)
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib)
  })
  const total = members.value.length
  const gap = codes.length > 1 ? 2.5 : 0
  let cursor = 0
  return codes.map((code) => {
    const n = counts.get(code)
    const raw = total ? (n / total) * RING : 0
    const len = Math.max(0, raw - gap)
    const slice = {
      code,
      n,
      label: portalRoleLabel(code) || '其他',
      color: colors[code] || colors.other,
      dash: `${len} ${RING - len}`,
      offset: -cursor,
    }
    cursor += raw
    return slice
  })
})

const quotaBars = computed(() => {
  const rows = [...quotas.value].sort((a, b) => Number(b.limit_value) - Number(a.limit_value)).slice(0, 6)
  const max = Math.max(1, ...rows.map((q) => Number(q.limit_value) || 0))
  return rows.map((q) => ({
    id: q.id,
    title: q.scope_name || `#${q.scope_id}`,
    meta: q.scope === 'token' ? 'API Key' : '租户',
    pct: Math.max(Number(q.limit_value) > 0 ? 4 : 0, Math.min(100, Math.round(((Number(q.limit_value) || 0) / max) * 100))),
    value: Number(q.limit_value || 0).toLocaleString('zh-CN'),
    off: q.status !== 'enabled',
  }))
})

const budgetBars = computed(() => {
  return [...budgets.value]
    .map((item) => {
      const limit = Number(item.limit_amount) || 0
      const spent = Number(item.spent) || 0
      const ratio = limit > 0 ? spent / limit : 0
      let tone = ''
      if (item.status !== 'enabled') tone = 'off'
      else if (ratio >= 1) tone = 'danger'
      else if (ratio >= 0.8) tone = 'warn'
      return {
        id: item.id,
        title: item.scope_name || `#${item.scope_id}`,
        meta: scopeLabel(item),
        spent,
        limit,
        ratio,
        width: Math.max(spent > 0 ? 4 : 0, Math.min(100, Math.round(ratio * 100))),
        pctLabel: limit > 0 ? `${Math.round(ratio * 100)}%` : '—',
        tone,
      }
    })
    .sort((a, b) => b.ratio - a.ratio)
    .slice(0, 6)
})

function emptyQuota() {
  return { id: null, scope: 'tenant', scope_id: 0, limit_value: 10000, status: 'enabled' }
}
function emptyBudget() {
  return { id: null, scope: 'tenant', scope_id: 0, tenant_id: 0, limit_amount: '1000', action: 'deny', status: 'enabled' }
}
function allowedSection(name) {
  if (name === 'accounts') return showAccounts.value
  if (name === 'usage') return showUsage.value
  if (name === 'quotas') return showQuotas.value
  if (name === 'budgets') return showBudgets.value
  return false
}
function preferredSection() {
  const q = typeof route.query.section === 'string' ? route.query.section : ''
  if (allowedSection(q)) return q
  if (showAccounts.value) return 'accounts'
  if (showQuotas.value) return 'quotas'
  if (showBudgets.value) return 'budgets'
  if (showUsage.value) return 'usage'
  return ''
}
function openSection(name, scroll = false) {
  if (!allowedSection(name)) return
  section.value = name
  if (route.query.section !== name) {
    router.replace({ query: { ...route.query, section: name } })
  }
  if (!scroll) return
  nextTick(() => {
    document.getElementById('ac-tabs')?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  })
}
function openMemberUsage(userId) {
  if (!showUsage.value) return
  section.value = 'usage'
  router.replace({ query: { section: 'usage', member: String(userId) } })
  nextTick(() => {
    document.getElementById('ac-tabs')?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  })
}
function statusText(s) {
  if (s === 'active') return '启用'
  if (s === 'pending') return '待启用'
  if (s === 'disabled') return '停用'
  return s
}
function money(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return v || '—'
  return n.toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
}
function formatWhen(v) {
  if (!v) return '—'
  return String(v).replace('T', ' ').slice(0, 16)
}
function inviteLabel(item) {
  if (item.phone) return item.phone
  if (item.email) return `${item.email} · 旧邀请`
  return '旧邀请'
}
function scopeLabel(item) {
  const scope = item?.scope || item
  if (scope === 'member') {
    const role = portalRoleLabel(item?.role_code) || memberRole(item?.scope_id)
    if (role) return role
  }
  return { tenant: '租户', token: 'API Key', member: '成员' }[scope] || scope
}
function memberRole(userID) {
  const row = (members.value || []).find((m) => Number(m.user_id || m.id) === Number(userID))
  return portalRoleLabel(row?.role_code)
}
function inviteError(e) {
  if (e.code === 'BINDING_HELD') return '该账号仍绑定在其他企业，请先解除原绑定'
  if (e.code === 'ALREADY_MEMBER') return '对方已经是本企业成员'
  if (e.code === 'INVITE_TARGET_MISSING') return '这个手机号还没有门户账号，请改为创建账号'
  if (e.code === 'INVITE_OPEN') return '这条邀请还在有效期内'
  if (e.code === 'KYC_REQUIRED') return '企业认证通过后才能邀请'
  if (e.message === 'invalid phone') return '请填写有效的 11 位手机号'
  return e.message
}

async function load() {
  const jobs = []
  if (hasCap('token.read')) {
    jobs.push(api.listTokens('active').then((d) => { tokens.value = d.items || [] }).catch(() => { tokens.value = [] }))
  }
  if (showAccounts.value || showBudgets.value) {
    jobs.push(api.listMembers().then((d) => { members.value = d.items || [] }).catch(() => { members.value = [] }))
  }
  if (showAccounts.value) {
    jobs.push(api.listEmailDomains().then((d) => { domains.value = d.items || [] }).catch(() => { domains.value = [] }))
    jobs.push(api.listInvites().then((d) => { invites.value = d.items || [] }).catch(() => { invites.value = [] }))
  }
  if (showQuotas.value) {
    jobs.push(api.listQuotas().then((d) => { quotas.value = d.items || [] }))
  }
  if (showBudgets.value) {
    jobs.push(api.listSpendBudgets().then((d) => { budgets.value = d.items || [] }))
  }
  await Promise.all(jobs)
}

function onQuotaScopeChange() {
  quotaForm.scope_id = 0
  if (quotaForm.scope === 'token' && tokens.value[0]) quotaForm.scope_id = tokens.value[0].id
}
function startQuotaCreate() {
  budgetEditing.value = false
  quotaTrack.openFresh(() => {
    Object.assign(quotaForm, emptyQuota())
    onQuotaScopeChange()
  })
  openSection('quotas')
}
function startQuotaEdit(item) {
  budgetEditing.value = false
  quotaTrack.openFresh(() => {
    Object.assign(quotaForm, {
      id: item.id,
      scope: item.scope,
      scope_id: item.scope_id,
      limit_value: item.limit_value,
      status: item.status,
    })
  })
}
async function saveQuota() {
  saving.value = true
  try {
    const body = {
      scope: quotaForm.scope,
      scope_id: Number(quotaForm.scope_id),
      period: 'monthly',
      limit_value: Number(quotaForm.limit_value),
      status: quotaForm.status,
    }
    if (quotaForm.id) await api.updateQuota(quotaForm.id, body)
    else await api.createQuota(body)
    quotaTrack.settle()
    quotaEditing.value = false
    toast.success('已保存，约 2 秒内对新请求生效')
    await load()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}
async function removeQuota(item) {
  const label = String(item.scope_name || item.scope_id)
  const ok = await askConfirm({
    level: 'danger',
    title: '删除月配额',
    message: `删除「${label}」的月配额。`,
    impact: ['删除后该对象不再受这条月配额限制', '不能撤销，需要时只能重新创建'],
    expect: label,
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteQuota(item.id)
    toast.success('已删除')
    await load()
  } catch (e) {
    toast.error(e)
  }
}

function onBudgetScopeChange() {
  budgetForm.scope_id = 0
  if (budgetForm.scope === 'token' && tokens.value[0]) budgetForm.scope_id = tokens.value[0].id
  if (budgetForm.scope === 'member' && members.value[0]) budgetForm.scope_id = members.value[0].user_id || members.value[0].id
  if (portal.value) budgetForm.tenant_id = session.data_scope?.tenant_id || 0
}
function startBudgetCreate() {
  quotaEditing.value = false
  budgetTrack.openFresh(() => {
    Object.assign(budgetForm, emptyBudget())
    onBudgetScopeChange()
  })
  openSection('budgets')
}
function startBudgetEdit(item) {
  quotaEditing.value = false
  budgetTrack.openFresh(() => {
    Object.assign(budgetForm, {
      id: item.id,
      scope: item.scope,
      scope_id: item.scope_id,
      tenant_id: item.tenant_id,
      limit_amount: item.limit_amount,
      action: item.action || 'deny',
      status: item.status,
    })
  })
}
async function saveBudget() {
  saving.value = true
  try {
    const body = {
      scope: budgetForm.scope,
      scope_id: Number(budgetForm.scope_id),
      period: 'monthly',
      limit_amount: String(budgetForm.limit_amount).trim(),
      action: budgetForm.action,
      status: budgetForm.status,
    }
    if (budgetForm.scope === 'tenant') body.tenant_id = Number(budgetForm.scope_id)
    else body.tenant_id = Number(budgetForm.tenant_id || session.data_scope?.tenant_id || 0)
    if (budgetForm.id) await api.updateSpendBudget(budgetForm.id, body)
    else await api.createSpendBudget(body)
    budgetTrack.settle()
    budgetEditing.value = false
    toast.success('已保存')
    await load()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}
async function removeBudget(item) {
  const label = String(item.scope_name || item.scope_id)
  const ok = await askConfirm({
    level: 'danger',
    title: '删除月消费预算',
    message: `删除「${label}」的月消费预算。`,
    impact: ['删除后该对象不再受这条预算限制', '不能撤销，需要时只能重新创建'],
    expect: label,
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteSpendBudget(item.id)
    toast.success('已删除')
    await load()
  } catch (e) {
    toast.error(e)
  }
}

function openMemberBudget(row) {
  quotaEditing.value = false
  budgetEditing.value = false
  budgetTarget.value = row
  budgetLimit.value = row.budget_id ? String(Number(row.budget_limit)) : '1000'
  budgetAction.value = row.budget_action === 'warn' ? 'warn' : 'deny'
  openSection('accounts')
  nextTick(() => memberBudgetTrack.present(false))
}
async function createSub() {
  saving.value = true
  try {
    const data = await api.createSubAccount({ display_name: subName.value, phone: subPhone.value })
    const phone = data.phone || subPhone.value
    // stays on screen until closed: the operator has to pass the initial password on
    toast.success(`请让员工打开客户门户，用手机号 ${phone} 和初始密码 123456 登录，首次登录必须修改。`, { timeout: 0 })
    const createdId = data.user_id
    subName.value = ''
    subPhone.value = ''
    memberTrack.settle()
    showCreate.value = false
    await load()
    const created = members.value.find((m) => m.user_id === createdId)
    if (created && canBudget.value) openMemberBudget(created)
  } catch (e) {
    if (e.code === 'PHONE_TAKEN') toast.error('这个手机号已有账号，请改用邀请员工')
    else if (e.code === 'SUB_ACCOUNT_DENIED') toast.error('个人主账号不能创建子账号')
    else if (e.code === 'MAIN_ACCOUNT_REQUIRED') toast.error('只有主账号可以创建子账号')
    else if (e.message === 'display_name is too long') toast.error('显示名不能超过 128 个字')
    else if (e.message === 'display_name is required') toast.error('请填写显示名')
    else if (e.message === 'invalid phone') toast.error('请填写有效的 11 位手机号')
    else toast.error(e)
  } finally {
    saving.value = false
  }
}
async function invite() {
  saving.value = true
  try {
    await api.inviteMember({ phone: invitePhone.value.trim() })
    toast.success('邀请已发给该手机号，对方在通知里选择是否加入。')
    invitePhone.value = ''
    inviteTrack.settle()
    showInvite.value = false
    await load()
  } catch (e) {
    const known = inviteError(e)
    if (known === e.message) toast.error(e)
    else toast.error(known)
  } finally {
    saving.value = false
  }
}
async function addDomain() {
  saving.value = true
  try {
    if (domainToken.value) {
      await api.verifyEmailDomain(domainToken.value.trim())
      domainToken.value = ''
      toast.success('邮箱域已验证')
      await load()
      return
    }
    const data = await api.createEmailDomain({ domain: domain.value })
    if (data.verify_token) domainToken.value = data.verify_token
    toast.success(data.verify_token ? '请提交验证码完成域名验证' : '已登记，请完成验证')
    await load()
  } catch (e) {
    if (e.code === 'KYC_REQUIRED') toast.error('企业认证通过后才能开放邮箱域')
    else if (e.code === 'DOMAIN_CONFLICT') toast.error('这个域名已被其他企业使用')
    else toast.error(e)
  } finally {
    saving.value = false
  }
}
async function saveMemberBudget() {
  if (!budgetTarget.value) return
  saving.value = true
  try {
    const body = {
      scope: 'member',
      scope_id: budgetTarget.value.user_id,
      tenant_id: Number(session.data_scope?.tenant_id || budgetTarget.value.tenant_id || 0),
      period: 'monthly',
      limit_amount: String(budgetLimit.value).trim(),
      action: budgetAction.value,
      status: 'enabled',
    }
    if (budgetTarget.value.budget_id) await api.updateSpendBudget(budgetTarget.value.budget_id, body)
    else await api.createSpendBudget(body)
    const name = budgetTarget.value.display_name || budgetTarget.value.phone || budgetTarget.value.email
    toast.success(`已保存 ${name} 的本月上限`)
    memberBudgetTrack.settle()
    budgetTarget.value = null
    await load()
  } catch (e) {
    if (e.message === 'same tenant, scope and period already exists') toast.error('这个成员本月已经有上限，请刷新后再改')
    else if (e.message === 'limit_amount must be a positive decimal') toast.error('请填写大于 0 的金额')
    else if (e.message === 'member does not belong to tenant') toast.error('这个成员不在当前企业里')
    else toast.error(e)
  } finally {
    saving.value = false
  }
}
async function removeSub(row) {
  const name = row.display_name || row.phone || '该子账号'
  const ok = await askConfirm({
    level: 'danger',
    title: '删除子账号',
    message: `删除「${name}」。`,
    impact: ['只有还没完成首次改密的子账号可以删除', '手机号会释放', '未吊销的 Key 会一并吊销，不能恢复'],
    expect: name,
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteSubAccount(row.user_id)
    toast.success('已删除，可以用正确的手机号重新创建')
    if (budgetTarget.value?.user_id === row.user_id) budgetTarget.value = null
    await load()
  } catch (e) {
    if (e.code === 'SUB_ACCOUNT_DELETE_DENIED') toast.error('只有还没完成首次改密的子账号可以删除')
    else if (e.code === 'MAIN_ACCOUNT_REQUIRED') toast.error('只有主账号可以删除')
    else toast.error(e)
  }
}
async function revokeInvite(item) {
  const ok = await askConfirm({
    level: 'caution',
    title: '撤销邀请',
    message: `撤销对「${inviteLabel(item)}」的邀请。`,
    impact: ['撤销后对方不能再选择是否加入', '需要时可以重新发起邀请'],
    confirmText: '确认撤销',
  })
  if (!ok) return
  try {
    await api.revokeInvite(item.id)
    toast.success('邀请已撤销')
    await load()
  } catch (e) {
    toast.error(e)
  }
}
async function setStatus(row, status) {
  if (status === 'disabled') {
    const name = row.display_name || row.phone || row.email
    const ok = await askConfirm({
      level: 'caution',
      title: '停用成员账号',
      message: `停用「${name}」。`,
      impact: ['未吊销的 API Key 会被冻结', '成员月上限会停用', '之后启用账号不会自动恢复这两项'],
      confirmText: '确认停用',
    })
    if (!ok) return
  }
  try {
    const data = await api.setMemberStatus(row.user_id, { status })
    if (status === 'disabled') {
      toast.success(`已停用。冻结了 ${data.frozen_keys || 0} 把 Key，停用了 ${data.budgets_disabled || 0} 条成员预算。`)
    } else if ((data.frozen_keys_remaining || 0) > 0 || (data.budgets_disabled_remaining || 0) > 0) {
      toast.success(`已启用。仍有 ${data.frozen_keys_remaining || 0} 把 Key 处于冻结，${data.budgets_disabled_remaining || 0} 条预算处于停用，不会自动恢复。`)
    } else {
      toast.success('已启用')
    }
    if (budgetTarget.value?.user_id === row.user_id) budgetTarget.value = null
    await load()
  } catch (e) {
    toast.error(e)
  }
}

watch(() => route.query.section, () => { section.value = preferredSection() }, { immediate: true })

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
