"""Start a loopback-only ClickHouse in a brand-new, disposable study directory.

The binary is supplied separately; this script never starts a global service.
"""
import argparse
import os
import pathlib
import subprocess
from xml.sax.saxutils import escape

p = argparse.ArgumentParser()
p.add_argument('--binary', required=True)
p.add_argument('--root', required=True, help='New directory; must not exist')
a = p.parse_args()
binary = pathlib.Path(a.binary).resolve(strict=True)
root = pathlib.Path(os.path.abspath(a.root))  # match Go filepath.Clean, preserve /tmp alias
root.mkdir(mode=0o700)  # refuses existing directories
data = root / 'serverdata'
data.mkdir(mode=0o700)
v = lambda path: escape(str(path))
config = f'''<clickhouse>
 <logger><level>warning</level><log>{v(root/'server.log')}</log><errorlog>{v(root/'error.log')}</errorlog><size>10M</size><count>1</count></logger>
 <path>{v(data)}/</path><tmp_path>{v(data)}/tmp/</tmp_path>
 <user_files_path>{v(data)}/user_files/</user_files_path>
 <format_schema_path>{v(data)}/format_schemas/</format_schema_path>
 <access_control_path>{v(data)}/access/</access_control_path>
 <users_config>{v(root/'users.xml')}</users_config>
 <http_port>58123</http_port><tcp_port>59000</tcp_port><listen_host>127.0.0.1</listen_host>
 <timezone>UTC</timezone><max_server_memory_usage>8589934592</max_server_memory_usage>
 <mark_cache_size>134217728</mark_cache_size><uncompressed_cache_size>0</uncompressed_cache_size>
 <background_pool_size>16</background_pool_size><background_schedule_pool_size>16</background_schedule_pool_size>
 <max_thread_pool_size>256</max_thread_pool_size>
</clickhouse>'''
users = '''<clickhouse>
 <profiles><default><max_threads>6</max_threads><max_memory_usage>4294967296</max_memory_usage><use_query_cache>0</use_query_cache></default></profiles>
 <users><default><password></password><networks><ip>127.0.0.1</ip></networks><profile>default</profile><quota>default</quota><access_management>1</access_management></default></users>
 <quotas><default></default></quotas>
</clickhouse>'''
for name, value in [('config.xml', config), ('users.xml', users)]:
    target = root / name
    target.write_text(value)
    target.chmod(0o600)
with (root / 'console.log').open('xb') as log:
    proc = subprocess.Popen([str(binary), 'server', '--config-file='+str(root/'config.xml')],
                            stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT,
                            start_new_session=True)
(root/'server.pid').write_text(str(proc.pid)+'\n')
print(f'Started private test server PID {proc.pid}; wait for http://127.0.0.1:58123/ping before running the harness.')
