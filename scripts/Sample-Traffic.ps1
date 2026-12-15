param(
    [string[]]$ExpectedPods = @(),
    [ValidateRange(1, 1000)][int]$Count = 30
)

$ErrorActionPreference = 'Stop'
Write-Host "Service request window starts: $([DateTime]::UtcNow.ToString('o'))"
$lines = & kubectl exec -n inventory-lab deployment/inventory-client -- /lab client -count $Count -interval 100ms
if ($LASTEXITCODE -ne 0) { throw 'Traffic sample failed. Inspect the client output above.' }
$responses = @($lines | ForEach-Object { $_ | ConvertFrom-Json })
if ($responses.Count -ne $Count) { throw "Expected $Count responses, received $($responses.Count)." }
if (@($responses | Where-Object { $_.error -or $_.status -ne 200 }).Count -gt 0) {
    throw 'At least one request failed.'
}

Write-Host 'First eight responses (every request uses the Service name):'
$responses | Select-Object -First 8 sequence, url, status, pod, stock | Format-Table -AutoSize
Write-Host "All $Count responses grouped by replica:"
$responses | Group-Object pod | Select-Object @{Name='Pod'; Expression={$_.Name}}, Count | Format-Table -AutoSize

if ($ExpectedPods.Count -gt 0) {
    $actual = @($responses.pod | Sort-Object -Unique)
    $difference = @(Compare-Object -ReferenceObject @($ExpectedPods | Sort-Object -Unique) -DifferenceObject $actual)
    if ($difference.Count -gt 0) {
        throw "Replica mismatch. Expected: $($ExpectedPods -join ', '); observed: $($actual -join ', '). Wait for routing convergence and rerun."
    }
}
Write-Host "PASS: $Count/$Count successful requests through http://inventory:8080/inventory"
Write-Host "Service request window ends: $([DateTime]::UtcNow.ToString('o'))"
