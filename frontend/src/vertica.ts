import { SQLDialect } from '@codemirror/lang-sql'

/** The reserved words of Vertica 25.3 (v_catalog.keywords), so a table needs quotes to have such a name. */
export const reserved = `all and any array as asc authorization between bigint binary bit boolean both
  case cast char char_length character_length check collate column constraint correlation create
  cross current_database current_date current_schema current_time current_timestamp current_user
  datediff datetime decimal decode default deferrable desc distinct else encoded end except exists
  extract false float for foreign from full grant group having ilike ilikeb in initially inner
  inout int integer intersect interval intervalym into is isnull join ksafe lateral leading left
  like likeb limit localtime localtimestamp match minus money natural nchar new none not notnull
  null nullsequal number numeric offset old on only or order out outer over overlaps overlay pinned
  position precision primary real references right row schema select session_user similar
  smalldatetime smallint some substring sysdate table text then time timeseries timestamp
  timestampadd timestampdiff timestamptz timetz timezone tinyint to trailing treat trim true
  unbounded union unique user using uuid varbinary varchar varchar2 when where window with
  within`.split(/\s+/)

// CodeMirror has no Vertica dialect. Words that are more often names, such as id or name, are left out.
export const Vertica = SQLDialect.define({
  doubleDollarQuotedStrings: true,
  operatorChars: '+-*/<>=~!@#%^&|`?',
  specialVar: '',
  types: `array bigint binary bit boolean bytea char date datetime decimal float int integer
  interval money nchar number numeric raw real row smalldatetime smallint text time timestamp
  timestamptz timetz tinyint uuid varbinary varchar`.replace(/\s+/g, ' '),
  keywords: [
    ...reserved,
    ...`add after aggregate alter analyze at begin by call cascade comment commit committed copy cube
    current database delete delimiter direct disabled do drop enabled enforcelength epoch escape
    explain export external filter first flex following function global grouping identity if
    increment index insert interpolate isolation language last latest load local materialize
    matched maxvalue merge minvalue next no nullcols nulls of owner parquet parser partition
    percent preceding previous privileges procedure profile projection range recursive refresh
    rename replace restrict return revoke role rollback rollup rows segmented sequence serializable
    session set sets show start statistics stdin storage swap system tablesample temp temporary
    transaction truncate unsegmented update use values view work`.split(/\s+/),
  ].join(' '),
})
