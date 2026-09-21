const svg = (body) =>
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 60 42" preserveAspectRatio="xMidYMid slice">${body}</svg>`

export const FLAGS = {
  cn: svg('<rect width="60" height="42" fill="#DE2910"/><polygon fill="#FFDE00" points="12,7 14.1,13.4 21,13.4 15.5,17.3 17.6,23.8 12,19.8 6.4,23.8 8.5,17.3 3,13.4 9.9,13.4"/>'),
  us: svg('<rect width="60" height="42" fill="#BF0A30"/><rect y="3.2" width="60" height="3.2" fill="#fff"/><rect y="9.6" width="60" height="3.2" fill="#fff"/><rect y="16" width="60" height="3.2" fill="#fff"/><rect y="22.4" width="60" height="3.2" fill="#fff"/><rect y="28.8" width="60" height="3.2" fill="#fff"/><rect y="35.2" width="60" height="3.2" fill="#fff"/><rect width="26" height="22.4" fill="#002868"/>'),
  eu: svg('<rect width="60" height="42" fill="#003399"/><circle cx="30" cy="21" r="8.5" fill="none" stroke="#FFCC00" stroke-width="2.4"/><circle cx="30" cy="12.5" r="1.35" fill="#FFCC00"/><circle cx="37.4" cy="15.6" r="1.35" fill="#FFCC00"/><circle cx="40.5" cy="22.5" r="1.35" fill="#FFCC00"/><circle cx="37.4" cy="29.4" r="1.35" fill="#FFCC00"/><circle cx="30" cy="32.5" r="1.35" fill="#FFCC00"/><circle cx="22.6" cy="29.4" r="1.35" fill="#FFCC00"/><circle cx="19.5" cy="22.5" r="1.35" fill="#FFCC00"/><circle cx="22.6" cy="15.6" r="1.35" fill="#FFCC00"/>'),
  hk: svg('<rect width="60" height="42" fill="#DE2910"/><circle cx="30" cy="21" r="8" fill="#fff"/><circle cx="30" cy="21" r="3.2" fill="#DE2910"/>'),
  jp: svg('<rect width="60" height="42" fill="#fff"/><circle cx="30" cy="21" r="9.5" fill="#BC002D"/>'),
  gb: svg('<rect width="60" height="42" fill="#012169"/><path d="M0,0 L60,42 M60,0 L0,42" stroke="#fff" stroke-width="9"/><path d="M0,0 L60,42 M60,0 L0,42" stroke="#C8102E" stroke-width="4"/><path d="M30,0 V42 M0,21 H60" stroke="#fff" stroke-width="14"/><path d="M30,0 V42 M0,21 H60" stroke="#C8102E" stroke-width="8"/>'),
  sg: svg('<rect width="60" height="21" fill="#EF3340"/><rect y="21" width="60" height="21" fill="#fff"/><circle cx="14" cy="11" r="6.2" fill="#fff"/><circle cx="16.5" cy="11" r="5.2" fill="#EF3340"/>'),
  kr: svg('<rect width="60" height="42" fill="#fff"/><ellipse cx="30" cy="21" rx="10" ry="10" fill="#CD2E3A"/><path d="M20,21 A10,10 0 0 1 40,21 A10,10 0 0 1 20,21" fill="#0047A0"/>'),
  tw: svg('<rect width="60" height="42" fill="#FE0000"/><rect width="30" height="21" fill="#000095"/><circle cx="15" cy="10.5" r="5.5" fill="#fff"/>'),
  au: svg('<rect width="60" height="42" fill="#012169"/><rect width="28" height="21" fill="#012169"/><path d="M0,0 L28,21 M28,0 L0,21" stroke="#fff" stroke-width="4"/><path d="M14,0 V21 M0,10.5 H28" stroke="#fff" stroke-width="6"/><path d="M14,0 V21 M0,10.5 H28" stroke="#E4002B" stroke-width="3"/><circle cx="44" cy="28" r="2.2" fill="#fff"/>'),
  ca: svg('<rect width="60" height="42" fill="#fff"/><rect width="16" height="42" fill="#FF0000"/><rect x="44" width="16" height="42" fill="#FF0000"/><polygon fill="#FF0000" points="30,8 33,16 42,16 35,21 38,30 30,24 22,30 25,21 18,16 27,16"/>'),
  ch: svg('<rect width="60" height="42" fill="#DA291C"/><rect x="25" y="10" width="10" height="22" fill="#fff"/><rect x="19" y="16" width="22" height="10" fill="#fff"/>'),
  in: svg('<rect width="60" height="14" fill="#FF9933"/><rect y="14" width="60" height="14" fill="#fff"/><rect y="28" width="60" height="14" fill="#138808"/><circle cx="30" cy="21" r="5" fill="none" stroke="#000088" stroke-width="1.4"/>'),
  th: svg('<rect width="60" height="42" fill="#A51931"/><rect y="7" width="60" height="28" fill="#fff"/><rect y="14" width="60" height="14" fill="#2D2A4A"/>'),
  my: svg('<rect width="60" height="42" fill="#CC0001"/><rect y="3.2" width="60" height="3.2" fill="#fff"/><rect y="9.6" width="60" height="3.2" fill="#fff"/><rect y="16" width="60" height="3.2" fill="#fff"/><rect y="22.4" width="60" height="3.2" fill="#fff"/><rect y="28.8" width="60" height="3.2" fill="#fff"/><rect y="35.2" width="60" height="3.2" fill="#fff"/><rect width="28" height="21" fill="#010066"/><circle cx="14" cy="10.5" r="5" fill="#FFCC00"/>'),
  ph: svg('<rect width="60" height="21" fill="#0038A8"/><rect y="21" width="60" height="21" fill="#CE1126"/><polygon fill="#FCD116" points="0,0 22,21 0,42"/>'),
  vn: svg('<rect width="60" height="42" fill="#DA251D"/><polygon fill="#FF0" points="30,8 32.6,16.2 41.4,16.2 34.4,21.2 37,29.4 30,24.4 23,29.4 25.6,21.2 18.6,16.2 27.4,16.2"/>'),
  id: svg('<rect width="60" height="21" fill="#CE1126"/><rect y="21" width="60" height="21" fill="#fff"/>'),
  mo: svg('<rect width="60" height="42" fill="#00785E"/><circle cx="30" cy="22" r="8" fill="none" stroke="#FFD100" stroke-width="2"/><rect x="27" y="10" width="6" height="16" fill="#FFD100"/>'),
  nz: svg('<rect width="60" height="42" fill="#00247D"/><rect width="28" height="21" fill="#00247D"/><path d="M0,0 L28,21 M28,0 L0,21" stroke="#fff" stroke-width="4"/><path d="M14,0 V21 M0,10.5 H28" stroke="#fff" stroke-width="6"/><path d="M14,0 V21 M0,10.5 H28" stroke="#CC142B" stroke-width="3"/><circle cx="44" cy="26" r="2.4" fill="#CC142B" stroke="#fff" stroke-width="0.7"/>'),
  br: svg('<rect width="60" height="42" fill="#009B3A"/><polygon fill="#FEDF00" points="30,6 54,21 30,36 6,21"/><circle cx="30" cy="21" r="7" fill="#002776"/>'),
  ae: svg('<rect width="14" height="42" fill="#FF0000"/><rect x="14" width="46" height="14" fill="#00732F"/><rect x="14" y="14" width="46" height="14" fill="#fff"/><rect x="14" y="28" width="46" height="14" fill="#000"/>'),
  sa: svg('<rect width="60" height="42" fill="#006C35"/><rect x="14" y="18" width="32" height="5" fill="#fff"/><rect x="36" y="23" width="10" height="3" fill="#fff"/>'),
  ru: svg('<rect width="60" height="14" fill="#fff"/><rect y="14" width="60" height="14" fill="#0039A6"/><rect y="28" width="60" height="14" fill="#D52B1E"/>'),
  kh: svg('<rect width="60" height="42" fill="#032EA1"/><rect y="10" width="60" height="22" fill="#E00025"/><rect x="22" y="16" width="16" height="12" fill="#fff"/>'),
}

export function flagMeta(cc) {
  const key = String(cc || '').toLowerCase()
  return {
    key,
    svg: FLAGS[key] || '',
    letters: key.slice(0, 2).toUpperCase() || '—',
  }
}
