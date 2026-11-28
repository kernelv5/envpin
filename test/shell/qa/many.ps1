# QA (T11 round 3): import N small secrets into workspace "many" (tag many) to test the size of ENVPIN_LOADED.
param([int]$Port, [string]$Token, [int]$N, [string]$Root = 'C:\path\to\temp\qa11')
$h = @{ Authorization = "Bearer $Token" }
try { $null = Invoke-RestMethod -Method POST -Uri "http://127.0.0.1:$Port/api/v1/workspaces" -Headers $h -Body '{"name":"many"}' -ContentType 'application/json' } catch {}
$sb = New-Object Text.StringBuilder
for ($i = 1; $i -le $N; $i++) { [void]$sb.Append(('MK_{0:D5}=v{0}' -f $i)).Append("`n") }
$r = Invoke-RestMethod -Method POST -Uri "http://127.0.0.1:$Port/api/v1/workspaces/many/import?tag=many" -Headers $h -Body ([Text.Encoding]::UTF8.GetBytes($sb.ToString())) -ContentType 'text/plain' -TimeoutSec 300
"imported=$($r.imported.Count) skipped=$($r.skipped.Count) warnings=$($r.warnings.Count)"
