"""Publish inspectable annual synthetic experiment records inside this repository."""
import hashlib
import json
import shutil
import statistics
import sys
from pathlib import Path

root = Path(sys.argv[1])
dest = Path(__file__).resolve().parents[2] / 'docs/benchmarks/2026-11-11/annual-report'
dest.mkdir(parents=True, exist_ok=True)
for name in ['fixture.json', 'results.jsonl', 'application-results.json', 'application-plans.json', 'read-probe.jsonl',
             'queries-365d-baseline.json', 'queries-365d-reworked.json', 'queries-30d-baseline.json', 'queries-30d-reworked.json']:
    if (root / name).exists():
        shutil.copyfile(root / name, dest / name)
records = [json.loads(line) for line in (dest / 'results.jsonl').read_text().splitlines()]
if (dest / 'read-probe.jsonl').exists():
    extra = [json.loads(line) for line in (dest / 'read-probe.jsonl').read_text().splitlines()]
    for record in extra:
        if record['profile'] == 'sqlite_current':
            record['profile'] = 'sqlite_current_recheck'
    records += extra
fixture = json.loads((dest / 'fixture.json').read_text())
app = json.loads((dest / 'application-results.json').read_text())

def value(profile, metric):
    matches = [r['median'] for r in records if r['profile'] == profile and r['metric'] == metric]
    return matches[-1] if matches else None

def sec(ms):
    return '未完成' if ms is None else f'{ms / 1000:.3f} 秒'

profiles = [('sqlite_current', '当前 SQLite'), ('sqlite_sequential_scan', 'SQLite 强制顺序扫描（补充）'),
            ('duckdb_same_sql_1thread', 'DuckDB 相同 SQL，每查询 1 线程（补充）'),
            ('duckdb_same_sql', 'DuckDB 相同 SQL，每查询最多 6 线程'),
            ('duckdb_reworked', 'DuckDB 聚合重写，每查询最多 6 线程')]
lines = ['# 年度报表：固定标本与优化实验', '',
         '2026-11-11。只使用新建合成数据；未读取 CleanIP/Umami 生产数据，未修改或部署服务逻辑。', '',
         '**结论：本机复现了年度报表十几秒到二十多秒的计算开销。列式分析路径明显更快；本次手工重写聚合没有优于 DuckDB 相同 SQL，不采用这项重写作为胜出方案。**', '',
         '## 固定标本', '',
         f"{fixture['pageviews']:,} 浏览量，{fixture['visits']:,} 次访问，{fixture['visitors']:,} 个访客标识，200 个国家，12 个月窗口中只有 6 个月有事件。", '',
         f"有序完整输入 SHA-256：`{fixture['input_sha256']}`。两引擎输入完全一致，查询完整返回结果逐项校验通过。", '',
         f"环境：macOS arm64、{fixture['cpus']} 逻辑 CPU、{fixture['go']}、SQLite {fixture['sqlite_version']}、DuckDB {fixture['duckdb_version']}。", '',
         '## 15 个报表查询族', '',
         '表内为 3 轮总耗时中位数；包含汇总、趋势和分类等 15 个查询族，最多同时 6 个查询，不包含应用结果缓存、HTTP、浏览器和网络。不是 Umami 或 TinyTraffic 完整应用跑分。', '',
         '| 方案 | 12 个月 | 30 天 |', '|---|---:|---:|']
for profile, label in profiles:
    lines.append(f"| {label} | {sec(value(profile, 'dashboard_365d'))} | {sec(value(profile, 'dashboard_30d'))} |")
a = value('sqlite_current', 'dashboard_365d')
b = value('duckdb_same_sql', 'dashboard_365d')
if a and b:
    lines += ['', f'主实验当前 SQLite 为 {a/b:.1f} 倍耗时。此比例只描述这份输入与这台机器；资源限制不同，不能外推为数据库通用排名或 VPS 提速承诺。']
lines += ['', '## 当前 Plost 实际报表函数', '',
          '调用现有 cachedReport / computeReport；基础 Report 的工作量与上面 15 查询族不同，不把两组数字直接作前后对照。', '',
          '| 顺序 | 时间范围 | 服务端函数耗时 |', '|---:|---|---:|']
for i, row in enumerate(app, 1):
    ms = row['elapsed_ms']
    duration = '<0.001 毫秒' if ms < 0.001 else (f'{ms:.3f} 毫秒' if ms < 1 else sec(ms))
    lines.append(f"| {i} | {row['period']} | {duration} |")
lines += ['', '现有内存缓存已经让再次切回很快，但首次计算仍慢，重启后缓存也会丢失。缓存命中数字不含 JSON 响应序列化、网络与前端渲染。', '',
          '## 持久化精确快照', '',
          '| 阶段 | 12 个月 | 30 天 |', '|---|---:|---:|',
          f"| 初次生成完整快照（含原始查询和写盘） | {sec(value('sqlite_persistent_exact_snapshot', 'build_365d'))} | {sec(value('sqlite_persistent_exact_snapshot', 'build_30d'))} |"]
for days in [365, 30]:
    assert value('sqlite_persistent_exact_snapshot', f'switch_back_{days}d') is not None
lines.append(f"| 重开快照数据库后读取及解码，中位数 | {value('sqlite_persistent_exact_snapshot', 'switch_back_365d'):.3f} 毫秒 | {value('sqlite_persistent_exact_snapshot', 'switch_back_30d'):.3f} 毫秒 |")
lines += ['', '快照保存完整精确返回结果，读取后逐项与原始结果校验；修订号改变会未命中。它不让首次计算自动消失，也没有证明任意新筛选都能毫秒返回。现有实验只实现不可变标本的快照，生产的持续更新与失效仍需开发。', '',
          '## 对 Plost 的建议', '',
          '1. 个人版继续 SQLite 默认；对常用且已结束的历史范围，优先验证后台精确快照与稳定截止时间，解决重复读取和重启后的等待。',
          '2. 若要求大库首次切换也快，继续验证独立 DuckDB 分析副本：SQLite 保留账号、设置、采集和事务；分析副本承担历史报表。必须有增量同步、进度水位、恢复/删除同步和结果一致性，不直接切换生产数据库。',
          '3. 前端继续让汇总、趋势与可见榜单分开返回；隐藏页签不触发大查询，切换后取消过期请求，避免慢的细分项挡住整个页面。当前项目已有分区接口，需在真实浏览器/VPS 上再验证剩余等待来源。',
          '4. 200 个国家本身不是主要计算量：真正成本来自对数百万行的读取、精确去重、会话分组与多榜单重复计算；这仍不是对 Umami 生产瓶颈的诊断。', '',
          '## 证据与边界', '',
          '- [方法、限制和复现命令](METHOD.md)', '- [验证状态与环境限制](VERIFICATION.md)', '- [固定输入清单](fixture.json)', '- [主实验原始结果](results.jsonl)',
          '- [应用实测](application-results.json)', '- [实际 SQLite 执行计划](application-plans.json)',
          '- [补充扫描与单线程查询实验](read-probe.jsonl)',
          '- [当前查询](queries-365d-baseline.json) / [重写查询](queries-365d-reworked.json)', '',
          'SQL 第一遍没有清空操作系统缓存。DuckDB 主实验每查询最多 6 线程、实例 1 GiB 内存上限；SQLite 最多 6 个读连接、每连接 4 MiB 缓存和文件临时存储，不是严格等额资源实验。未测峰值 RSS。合成流量分布与真实站点不同；没有生产掉电、并发写入、导入、恢复、权限、实时一致性或浏览器端到端验证。']
(dest / 'README.md').write_text('\n'.join(lines) + '\n')
source_paths = [Path(__file__).with_name('annual_study.go'), Path(__file__).with_name('annual_study_test.go'),
                Path(__file__).resolve().parents[2] / 'internal/plost/annual_fixture_bench_test.go']
manifest = {str(p.relative_to(Path(__file__).resolve().parents[2])): hashlib.sha256(p.read_bytes()).hexdigest() for p in source_paths}
(dest / 'source-sha256.json').write_text(json.dumps(manifest, indent=2) + '\n')
print(dest / 'README.md')
