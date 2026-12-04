// Uses installed Google Chrome only. No bundled Chromium or Safari.
import {writeFile,mkdir} from 'node:fs/promises';
import path from 'node:path';
import {pathToFileURL} from 'node:url';
const {chromium}=await import(process.env.PLOST_PLAYWRIGHT_MODULE||'playwright');
const dir=path.resolve(process.argv[2]);
const browser=await chromium.launch({channel:'chrome',headless:true});
const page=await browser.newPage({viewport:{width:1200,height:1000},deviceScaleFactor:1});
const errors=[];page.on('pageerror',e=>errors.push(String(e)));
await page.goto(pathToFileURL(path.join(dir,'index.html')).href);
await page.waitForFunction(()=>window.benchmarkReady===true);
let checked=0;
for(const lang of ['zh','en'])for(const theme of ['light','dark'])for(const size of [100000,1000000,3000000])for(const metric of ['summary_1d','summary_30d','page_visitors_30d','entry_pages_30d','trend_30d','bulk_append_64','bulk_append_256','bulk_append_16384','bulk_shuffled_64','bulk_shuffled_256','bulk_shuffled_16384','storage_before','storage_all_parts']){
 await page.evaluate(opts=>window.setBenchmarkView(opts),{lang,theme,size,metric});
 const actual=await page.locator('#values tr').count();if(actual!==3)throw Error('Missing exact values');checked++;
}
// Exercise real controls, not only the rendering helper.
await page.locator('[data-size="1000000"]').click();
await page.selectOption('#metric','trend_30d');
if(!await page.locator('#chart-title').textContent().then(v=>v.includes('1,000,000')))throw Error('Size interaction failed');
await page.locator('#language').click();await page.locator('#theme').click();
await page.waitForTimeout(750);
await mkdir(path.join(dir,'checks'),{recursive:true});
for(const width of [1200,360])for(const theme of ['light','dark'])for(const lang of ['zh','en']){
 await page.setViewportSize({width,height:1000});
 await page.evaluate(opts=>window.setBenchmarkView(opts),{lang,theme,size:3000000,metric:'summary_30d'});
 await page.waitForTimeout(100);
 const overflow=await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth+1);
 if(overflow)throw Error('Horizontal overflow at '+width);
 await page.screenshot({path:path.join(dir,'checks',`viewer-${width}-${theme}${lang==='en'?'-en':''}.png`),fullPage:true});
}
// Export the current chart using the viewer's real download interaction.
await page.setViewportSize({width:1200,height:1000});
await page.evaluate(()=>window.setBenchmarkView({lang:'zh',theme:'light',size:3000000,metric:'summary_30d'}));
const downloadPromise=page.waitForEvent('download');await page.locator('#download').click();
const download=await downloadPromise;await download.saveAs(path.join(dir,'plost-clickhouse-query-detail.png'));
// Share image: six read families plus ingestion/storage, from the same observed records.
for(const lang of ['zh','en'])for(const theme of ['light','dark']){
 const png=await page.evaluate(({lang,theme})=>{
  window.setBenchmarkView({lang,theme,size:3000000,metric:'summary_30d'});
  const data=JSON.parse(document.getElementById('benchmark-data').textContent),records=data.records,colors=theme==='dark'?['#bc9bff','#69baf0','#eab46b','#76c9a8']:['#7652d6','#287db4','#b16d15','#238367'],ink=theme==='dark'?'#f1f1f3':'#202024',muted=theme==='dark'?'#b3b3bc':'#60606b',paper=theme==='dark'?'#181818':'#ffffff',line=theme==='dark'?'#3a3a40':'#e4e4e7';
  const engines=['sqlite','clickhouse_1','clickhouse_6'],names=lang==='zh'?['SQLite（已优化）','ClickHouse · 1线程','ClickHouse · 6线程']:['SQLite optimized','ClickHouse · 1 thread','ClickHouse · 6 threads'];
  const metrics=['summary_1d','summary_30d','page_visitors_30d','entry_pages_30d','trend_30d'];
  const labels=lang==='zh'?['完整 24 小时汇总','完整 30 天汇总','页面访客榜','入口页面','访问趋势']:['Complete 24h summary','Complete 30d summary','Page visitors','Entry pages','Trend'];
  const get=(e,m)=>records.find(r=>r.engine===e&&r.rows===3000000&&r.metric===m).median;
  const fmt=n=>new Intl.NumberFormat('en-US',{maximumFractionDigits:0}).format(n);
  const graph=document.createElement('canvas');graph.width=1680;graph.height=720;
  const chart=new Chart(graph,{type:'bar',data:{labels,datasets:engines.map((e,i)=>({label:names[i],data:metrics.map(m=>get(e,m)),backgroundColor:colors[i],borderWidth:0,borderRadius:3,maxBarThickness:24}))},plugins:[{id:'labels',afterDatasetsDraw(c){const x=c.ctx;x.save();x.font='22px system-ui';x.textBaseline='middle';x.fillStyle=ink;c.data.datasets.forEach((ds,i)=>c.getDatasetMeta(i).data.forEach((bar,j)=>{x.fillText(ds.data[j]===null?(lang==='zh'?'超时（见记录）':'Timeout; see record'):fmt(ds.data[j]),ds.data[j]===null?c.chartArea.left+8:bar.x+8,bar.y)}));x.restore()}}],options:{responsive:false,animation:false,devicePixelRatio:1,indexAxis:'y',layout:{padding:{right:96}},plugins:{legend:{display:false},tooltip:{enabled:false}},scales:{x:{beginAtZero:true,grid:{color:line},border:{display:false},ticks:{color:muted,font:{size:22},maxTicksLimit:6},title:{display:true,text:lang==='zh'?'查询耗时（毫秒） · 越短越好':'Query latency (ms) · Lower is better',color:muted,font:{size:18}}},y:{grid:{display:false},border:{display:false},ticks:{color:ink,font:{size:24}}}}}});
  const c=document.createElement('canvas');c.width=1800;c.height=1536;const x=c.getContext('2d');x.fillStyle=paper;x.fillRect(0,0,1800,1536);x.fillStyle=ink;x.font='600 26px system-ui';x.fillText('Plost / ClickHouse measurements',60,60);x.font='600 44px system-ui';x.fillText(lang==='zh'?'300 万条事件，ClickHouse 能快多少。':'3 million events. How much faster is ClickHouse?',60,136);x.fillStyle=muted;x.font='22px system-ui';x.fillText(lang==='zh'?'完整汇总包含五项指标 · 相同输入，精确结果一致 · 查询线程分别为 1 和 6':'Five-metric summaries · Identical input and exact results · ClickHouse query caps: 1 and 6 threads',60,184);
  names.forEach((name,i)=>{x.fillStyle=colors[i];x.fillRect(60+i*540,222,12,12);x.fillStyle=ink;x.font='24px system-ui';x.fillText(name,84+i*540,238)});
  x.drawImage(graph,60,272,1680,720);
  x.fillStyle=line;x.fillRect(60,1008,1680,1);
  const title=lang==='zh'?['追加批量 64（条/秒） ↑','乱序批量 256（条/秒） ↑','乱序批量 16384（条/秒） ↑','有效数据与索引（MiB） ↓','含待清理旧块（MiB） ↓']:['Append batch 64 (events/s) ↑','Shuffled batch 256 (events/s) ↑','Shuffled batch 16384 (events/s) ↑','Active data + indexes (MiB) ↓','Including obsolete parts (MiB) ↓'];
  for(let row=0;row<5;row++){const y=1052+row*48;x.fillStyle=muted;x.font='20px system-ui';x.fillText(title[row],60,y);['sqlite','clickhouse_6'].forEach((e,i)=>{x.fillStyle=ink;x.font='500 22px system-ui';const key=['bulk_append_64','bulk_shuffled_256','bulk_shuffled_16384','storage_before','storage_all_parts'][row];const value=get(e,key)/(row>=3?1048576:1);x.fillText(`${i===0?'SQLite':'ClickHouse'}  ${fmt(value)}`,680+i*540,y)})}
  x.fillStyle=muted;x.font='18px system-ui';x.fillText(data.versions.map(v=>`${v.engine==='sqlite'?'SQLite':'ClickHouse'} ${v.version}`).join(' · '),60,1288);
  x.fillText('Apple M5 Max · 18 logical CPUs · 64 GiB RAM · macOS 27.3 · 2026.11.11',60,1320);
  x.fillText(lang==='zh'?'SQLite：WAL/NORMAL，4 MiB/连接；CH：查询内存上限 4 GiB，标记缓存 128 MiB。资源预算不同。':'SQLite: WAL/NORMAL, 4 MiB/conn. CH: 4 GiB query limit, 128 MiB mark cache. Resource budgets differ.',60,1352);
  x.fillText(lang==='zh'?'读取预热后测 5 次；写入为预分配编号的同步批量提交，测 3 次，不含逐事件所属访问查询。':'Reads: 5 warm samples. Writes: 3 synchronous bulk trials with preassigned IDs, excluding per-event session lookups.',60,1384);
  x.fillText(lang==='zh'?'写入与占用统一测一次，不重复计算线程组。CH 两项占用分别为有效压缩 parts 与当时全部 parts，不含服务固定开销。':'Writes/storage are measured once. CH storage shows active and all parts at the sample time, excluding fixed service overhead.',60,1416);
  x.fillText(lang==='zh'?'CH 未接入当前 Go 后端。没有预计算汇总或近似去重。预热、有限突发实测不代表生产容量。':'CH is not a current Go backend. No precomputed summaries or approximate counts. Warm bursts are not production capacity.',60,1448);
  const url=c.toDataURL('image/png');chart.destroy();return url;
 },{lang,theme});
 const filename=`plost-clickhouse-${theme}${lang==='en'?'-en':''}.png`;
 await writeFile(path.join(dir,filename),Buffer.from(png.split(',')[1],'base64'));
}
// Reduced motion must disable animated updates.
await page.emulateMedia({reducedMotion:'reduce'});
await page.evaluate(()=>window.setBenchmarkView({metric:'trend_30d',animate:true}));
if(await page.evaluate(()=>Chart.getChart(document.getElementById('chart')).options.animation.duration)!==0)throw Error('Reduced motion is not respected');
if(errors.length)throw Error(errors.join('\n'));
await writeFile(path.join(dir,'checks','verification.json'),JSON.stringify({browser:'Google Chrome',chartStatesChecked:checked,viewports:[360,1200],themes:['light','dark'],languages:['zh','en'],realControls:'passed',pngDownload:'passed',horizontalOverflow:false,pageErrors:errors,checkedAt:'2026-11-11'},null,2));
await browser.close();
console.log(JSON.stringify({chartStatesChecked:checked,pngExports:5,errors}));
