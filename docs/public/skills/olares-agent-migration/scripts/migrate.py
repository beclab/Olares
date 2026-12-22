import runpy
import sys
from pathlib import Path

if len(sys.argv) < 2 or sys.argv[1] not in ('openclaw', 'hermes'):
    raise SystemExit('Usage: migrate.py {openclaw,hermes} {status,migrate,rollback} [--confirm]')
runpy.run_path(str(Path(__file__).with_name(sys.argv[1] + '_transfer.py')), run_name='__main__')
