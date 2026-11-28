"""Generate QA fixture .env files for ep import/export (T15).

usage: python gen_fixtures.py <outdir>
Writes realistic.env (bash-compatible subset, 60+ lines), crlf_bom.env, edgy.env (dotenv-only
semantics), and misc files. Bytes are written exactly (no newline translation).
"""
import os
import sys

out = sys.argv[1]
os.makedirs(out, exist_ok=True)


def w(name, text, enc="utf-8"):
    with open(os.path.join(out, name), "wb") as f:
        f.write(text if isinstance(text, bytes) else text.encode(enc))


PEM = """-----BEGIN RSA PRIVATE KEY-----
MIIEowIBAAKCAQEAu1SU1LfVLPHCozMxH2Mo4lgOEePzNm0tRgeLezV6ffAt0gun
VTLw7onLRnrq0/IzW7yWR7QkrmBL7jTKEn5u+qKhbwKfBstIs+bMY2Zkp18gnTxK
LxoS2tFczGkPLPgizskuemMghRniWaoLcyehkd3qqGElvW/VDL5AaWTg0nLVkjRo
-----END RSA PRIVATE KEY-----"""

realistic = f"""# ============================================================
# Realistic project .env  (Rails / Node / Django / Laravel / compose mix)
# ============================================================

# --- Rails ---
RAILS_ENV=production
RAILS_MASTER_KEY=0123456789abcdef0123456789abcdef
SECRET_KEY_BASE=a3f1c9d2e8b74a56b0c1d2e3f4a5b6c7d8e9f0a1b2c3d4e5f6a7b8c9d0e1f2a3
DATABASE_URL=postgres://app:p%40ss%23word@db.internal:5432/app_production?sslmode=require&pool=5
REDIS_URL=redis://:s3cr3t@cache.internal:6379/0

# --- Node ---
NODE_ENV=production
PORT=3000
export JWT_SECRET=super-secret-jwt-value
export   SESSION_SECRET  =  spaced-out-secret
API_BASE_URL=https://api.example.com/v1/users?id=1#fragment
STRIPE_KEY=sk_fake_51H8abcDEFghiJKLmnoPQRstu
GITHUB_TOKEN=ghp_abcdefghijklmnopqrstuvwxyz0123456789

# --- Django ---
DJANGO_SETTINGS_MODULE=config.settings.production
DJANGO_SECRET_KEY='dj@ng0-ins3cure-$not-expanded-`nor-this`-#notcomment'
ALLOWED_HOSTS="example.com,www.example.com"
DEBUG=False
EMAIL_HOST_PASSWORD="p@ss\\"word with \\"quotes\\" and \\\\ backslash and \\$dollar"

# --- Laravel ---
APP_NAME="My App"
APP_KEY=base64:Zm9vYmFyYmF6cXV4MTIzNDU2Nzg5MDEyMzQ1Njc4OTA=
APP_DEBUG=false
APP_URL=http://localhost
DB_CONNECTION=mysql
DB_HOST=127.0.0.1
DB_PORT=3306
DB_DATABASE=laravel
DB_USERNAME=root
DB_PASSWORD="pa ss=wo#rd"
MAIL_MAILER=smtp
MAIL_FROM_ADDRESS="hello@example.com"
MAIL_FROM_NAME="${{APP_NAME}}"

# --- docker-compose ---
POSTGRES_USER=postgres
POSTGRES_PASSWORD=postgres
POSTGRES_DB=app
COMPOSE_PROJECT_NAME=myproj
MYSQL_ROOT_PASSWORD='root pass with spaces'

# --- misc values ---
BASE64_BLOB=SGVsbG8sIFdvcmxkISBUaGlzIGlzIGEgYmFzZTY0IGJsb2I=====
EQUALS_IN_VALUE=a=b=c=d
JSON_BLOB='{{"a":1,"b":[1,2,3],"c":"x y","d":{{"e":"f"}}}}'
JSON_BLOB2="{{\\"k\\":\\"v\\",\\"n\\":[1,2]}}"
URL_WITH_HASH=https://example.com/path#anchor
HASH_AFTER_SPACE=value # this is a comment
QUOTED_HASH="value # not a comment"
SINGLE_QUOTED_HASH='value # not a comment either'
TRAILING_SPACES=trailing   
LEADING_AND_TRAILING_QUOTED="  padded  "
UNICODE_VALUE=héllo-wörld-日本語-🔐
UNICODE_QUOTED="日本語 🔐 émoji"
WINDOWS_PATH='C:\\Users\\admin\\app'
EMPTY_QUOTED_DQ=""
EMPTY_QUOTED_SQ=''
SPACE_VALUE=" "
MULTI_LINE_PEM="{PEM}"
MULTI_LINE_SQ='line one
line two
line three'
AFTER_MULTILINE=ok
TAB_INSIDE="a	b"
SLASHES=/usr/local/bin:/usr/bin:/bin
SEMI=a;b;c
AMP=a&b|c
PCT=100%
TILDE=~/dir
STAR=*
PAREN="(a) [b] {{c}}"
LAST_KEY=the-end
"""
w("realistic.env", realistic)

# CRLF + BOM variant of a trimmed realistic file
crlf = "\r\n".join(
    [
        "# windows file",
        "A_KEY=alpha",
        "export B_KEY=beta",
        'C_KEY="gamma delta"',
        "D_KEY='eps'",
        "",
        "E_KEY=trailing  ",
        'F_KEY="multi',
        'line"',
        "G_KEY=https://x.example/a#b",
        "H_KEY=val # c",
        "",
    ]
)
w("crlf_bom.env", b"\xef\xbb\xbf" + crlf.encode())
w("crlf_nobom.env", crlf.encode())

# dotenv-only semantics (NOT bash compatible): \n escapes, KEY = value, duplicates
edgy = """# edgy
NEWLINE_ESC="line1\\nline2\\ttab"
SPACED = value with spaces
DUP=first
DUP=second
export EXPORTED="x y"
exportish=notprefix
export_key=underscore
Mixed_Case_9=ok
_LEADING=ok
"""
w("edgy.env", edgy)

# empty values
w("empty_value.env", "A=1\nEMPTY=\nB=2\n")

# malformed - values must never appear in errors
w("bad1.env", "OK=fine\nSECRETLEAK=\"unterminated value TOPSECRET123\nNEXT=1\n")
w("bad2.env", "OK=fine\n1BAD=TOPSECRET456\nGOOD=2\nnoequalsTOPSECRET789\nQ=\"abc\"TOPSECRET000\n")
w("bad3.env", "A=1\nINVALID-KEY=TOPSECRETxyz\nSP ACE=TOPSECRETabc\n")

# json forms
w("flat.json", '{"J_ONE":"one","J_TWO":"two words","J_THREE":"q\\"uote $x `b`\\nnl"}')
w(
    "items.json",
    '[{"key":"I_ONE","value":"v1","type":"secret","tags":["prod","web"],"description":"first","sensitive":true},'
    '{"key":"I_NOTE","value":"a note\\nbody","type":"note","tags":["prod"]},'
    '{"key":"I_PLAIN","value":"visible","type":"secret","sensitive":false,"tags":["dev"]}]',
)
w("hostile.env", "H1=\"a'b\\\"c\\$d\"\nH2='x\"y$z`w`'\nH3=back\\\\slash\nH4=\"$(echo pwn)\"\nH5='$(echo pwn) `id`'\nH6=;rm -rf /\n")
print("ok")
