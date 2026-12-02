export type TimeZoneOption = {
  label: string
  value: string
}

export type TimeZoneOptionGroup = {
  label: string
  options: TimeZoneOption[]
}

export function formatTimeZoneUTCOffset(timeZone: string, date = new Date()): string {
  const offset = new Intl.DateTimeFormat('en-US', { timeZone, timeZoneName: 'longOffset' })
    .formatToParts(date)
    .find((part) => part.type === 'timeZoneName')
    ?.value
  if (!offset || offset === 'GMT') return 'UTC+00:00'

  const match = /^GMT([+-])(\d{1,2})(?::(\d{2}))?$/.exec(offset)
  if (!match) return offset.replace('GMT', 'UTC')
  return `UTC${match[1]}${match[2].padStart(2, '0')}:${match[3] ?? '00'}`
}

const commonChineseLabels: Record<string, string> = {
  UTC: '协调世界时',
  'Asia/Shanghai': '中国标准时间',
  'Asia/Hong_Kong': '香港时间',
  'Asia/Taipei': '台北时间',
  'Asia/Tokyo': '日本标准时间',
  'Asia/Seoul': '韩国标准时间 (首尔)',
  'Asia/Singapore': '新加坡时间',
  'Asia/Dubai': '迪拜时间',
  'Europe/London': '英国时间 (伦敦)',
  'Europe/Berlin': '欧洲中部时间 (柏林)',
  'Europe/Paris': '巴黎时间',
  'Europe/Moscow': '莫斯科时间',
  'America/New_York': '美国东部时间 (纽约)',
  'America/Chicago': '美国中部时间 (芝加哥)',
  'America/Denver': '美国山地时间 (丹佛)',
  'America/Los_Angeles': '美国西部时间 (洛杉矶)',
  'Australia/Sydney': '悉尼时间',
  'Pacific/Auckland': '奥克兰时间',
}

const regionGroupLabels: Array<[string, string]> = [
  ['UTC', '协调世界时'],
  ['Asia', '亚洲'],
  ['Europe', '欧洲'],
  ['America', '美洲'],
  ['Pacific', '太平洋'],
  ['Australia', '大洋洲'],
  ['Africa', '非洲'],
  ['Atlantic', '大西洋'],
  ['Indian', '印度洋'],
]

function buildTimeZoneOptionGroups(): TimeZoneOptionGroup[] {
  const supported = typeof Intl.supportedValuesOf === 'function'
    ? Intl.supportedValuesOf('timeZone')
    : Object.keys(commonChineseLabels)
  const buckets = new Map<string, TimeZoneOption[]>()
  for (const [prefix] of regionGroupLabels) buckets.set(prefix, [])

  const seen = new Set<string>()
  const addZone = (value: string) => {
    if (seen.has(value)) return
    seen.add(value)
    const region = value === 'UTC' ? 'UTC' : value.split('/')[0] ?? ''
    const list = buckets.get(region)
    if (!list) return
    const display = commonChineseLabels[value] ?? value.replace(/_/g, ' ')
    list.push({ value, label: `${display} (${formatTimeZoneUTCOffset(value)})` })
  }

  // 常用中文时区优先排列，其余由运行环境内置的 IANA 时区清单自动补全。
  for (const value of Object.keys(commonChineseLabels)) addZone(value)
  for (const value of supported) addZone(value)

  return regionGroupLabels
    .map(([prefix, label]) => ({ label, options: buckets.get(prefix) ?? [] }))
    .filter((group) => group.options.length > 0)
}

export const timeZoneOptionGroups: TimeZoneOptionGroup[] = buildTimeZoneOptionGroups()
