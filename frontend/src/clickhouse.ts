import { SQLDialect } from '@codemirror/lang-sql'

// Type names are case-sensitive.
const types =
  `AggregateFunction Array BFloat16 Bool Date Date32 DateTime DateTime64 Decimal Dynamic Enum16
  Enum8 FixedString Float32 Float64 IPv4 IPv6 Int128 Int16 Int256 Int32 Int64 Int8 JSON
  LowCardinality Map Nested Nullable SimpleAggregateFunction String Time Time64 Tuple UInt128 UInt16
  UInt256 UInt32 UInt64 UInt8 UUID Variant`.split(/\s+/)

// CodeMirror has no ClickHouse dialect. The words come from system.keywords without the ones that
// are more often names, such as id or name.
export const ClickHouse = SQLDialect.define({
  backslashEscapes: true,
  hashComments: true,
  slashComments: true,
  doubleDollarQuotedStrings: true,
  identifierQuotes: '"`',
  types: types.join(' ').toLowerCase(),
  keywords: `add after alias all alter and anti any array as asc asof attach between by case cast
    check cluster codec column comment constraint create cross cube current database databases
    default delete desc describe detach dictionary distinct drop else end engine except exchange
    exists explain fetch fill final following for format from full function global grant granularity
    group grouping having ilike in index inner insert interpolate intersect interval into is join
    kill lateral layout left lifetime like limit materialize materialized modify not null offset on
    optimize or order outer outfile over partition paste populate preceding prewhere primary
    projection qualify query range recursive refresh rename replace revoke right rollup row rows
    sample select semi set sets settings show source step sync system table tables temporary then
    ties to top totals truncate ttl unbounded undrop union update use using values view when where
    window with`.replace(/\s+/g, ' '),
})

const cased = new Map(types.map((name) => [name.toLowerCase(), name]))

/** Suggests a keyword, or a type with its exact letter case. */
export const keyword = (label: string, type: string) => ({
  label: (type === 'type' && cased.get(label)) || label,
  type,
  boost: -1,
})
