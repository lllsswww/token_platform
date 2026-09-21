function row(value, name, country, flag, aliases = '') {
  return {
    value,
    label: `${value} · ${name}`,
    hint: country,
    flag,
    search: `${value} ${name} ${country} ${aliases}`.toLowerCase(),
  }
}

export const CURRENCY_OPTIONS = [
  row('CNY', '人民币', '中国', 'cn', 'rmb yuan 元 人民币 china'),
  row('USD', '美元', '美国', 'us', 'dollar 美金 america'),
  row('EUR', '欧元', '欧盟', 'eu', 'euro 欧罗'),
  row('HKD', '港币', '中国香港', 'hk', '港元 hongkong hong kong'),
  row('MOP', '澳门元', '中国澳门', 'mo', 'pataca macau'),
  row('TWD', '新台币', '中国台湾', 'tw', 'nt 台币 taiwan'),
  row('JPY', '日元', '日本', 'jp', 'yen 円 japan'),
  row('KRW', '韩元', '韩国', 'kr', 'won 韩币 korea'),
  row('SGD', '新加坡元', '新加坡', 'sg', 'singapore'),
  row('AUD', '澳元', '澳大利亚', 'au', 'australia 澳洲'),
  row('CAD', '加元', '加拿大', 'ca', 'canada'),
  row('GBP', '英镑', '英国', 'gb', 'pound sterling uk britain'),
  row('CHF', '瑞士法郎', '瑞士', 'ch', 'franc swiss'),
  row('NZD', '新西兰元', '新西兰', 'nz', 'kiwi'),
  row('THB', '泰铢', '泰国', 'th', 'baht thailand'),
  row('MYR', '林吉特', '马来西亚', 'my', 'ringgit malaysia'),
  row('IDR', '印尼盾', '印度尼西亚', 'id', 'rupiah indonesia'),
  row('PHP', '菲律宾比索', '菲律宾', 'ph', 'peso philippines'),
  row('VND', '越南盾', '越南', 'vn', 'dong vietnam'),
  row('INR', '印度卢比', '印度', 'in', 'rupee india'),
  row('KHR', '瑞尔', '柬埔寨', 'kh', 'riel cambodia'),
  row('AED', '迪拉姆', '阿联酋', 'ae', 'dirham uae'),
  row('SAR', '里亚尔', '沙特阿拉伯', 'sa', 'riyal saudi'),
  row('BRL', '雷亚尔', '巴西', 'br', 'real brazil'),
  row('RUB', '卢布', '俄罗斯', 'ru', 'ruble russia'),
]

const byCode = new Map(CURRENCY_OPTIONS.map((c) => [c.value, c]))

export function currencyMeta(code) {
  const value = String(code || 'CNY').trim().toUpperCase() || 'CNY'
  return byCode.get(value) || {
    value,
    label: value,
    hint: '',
    flag: '',
    search: value.toLowerCase(),
  }
}
