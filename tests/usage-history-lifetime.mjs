// Reject malformed lifetime evidence rather than falling back to a recent slope.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
const source=(await readFile(new URL('../page.go',import.meta.url),'utf8')).split('// BEGIN usage history model')[1].split('// END usage history model')[0];
const context=vm.createContext({});vm.runInContext(source+'\nthis.model=usageHistoryModel;',context);
const now=2000000000, reset=now+7*86400;
const points=[{at:now-60,remaining_percent:100,reset_at:reset},{at:now,remaining_percent:97,reset_at:reset}];
const average={percent_per_day:2,since:now-30*86400,covered_seconds:23*86400};
const data={provider:'chatgpt',remaining_percent:97,reset_at:reset,observed_at:now,stale:false,gap_seconds:180,points,forecast_points:points};
for (const value of [undefined,null,{},...[-1,Infinity,NaN,'2',null].map(percent_per_day=>({...average,percent_per_day})),...[0,now+1,now-.1,'1'].map(since=>({...average,since})),...[0,-1,1.5,Infinity,'60'].map(covered_seconds=>({...average,covered_seconds}))]) {
  assert.equal(context.model({...data,lifetime_average:value},'24h',now).forecast,null,'Invalid lifetime data cannot activate either the new forecast or a recent fallback');
}
const idle=context.model({...data,lifetime_average:{...average,percent_per_day:0}},'24h',now).forecast;
assert.equal(idle.end.at,reset);
assert.equal(idle.end.remaining_percent,97,'Zero lifetime consumption projects a flat balance through reset');
const depleted=context.model({...data,remaining_percent:0,lifetime_average:average},'24h',now).forecast;
assert.equal(depleted.end.at,now,'An already depleted balance does not extend to reset');
assert.equal(depleted.end.remaining_percent,0);
const brave=context.model({...data,provider:'brave',lifetime_average:average},'week',now).forecast;
assert.equal(brave.percentPerDay,2);
assert.equal(brave.end.remaining_percent,83,'Brave uses the same server-authoritative lifetime projection');
console.log('PASS invalid lifetime evidence, zero pace, depleted balances and Brave lifetime projection');
