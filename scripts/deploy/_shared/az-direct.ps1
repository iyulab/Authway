# ============================================================
# az — passes its arguments to the Azure CLI exactly as written
# ============================================================
# On Windows `az` is a batch file (az.cmd). PowerShell hands a batch file its
# arguments through cmd.exe, which reads `&` as the end of a command and `|`,
# `<`, `>`, `^` and `%…%` as its own syntax — so a value such as a connection
# string with `?sslmode=require&max_conns=5` reached `az` cut at the `&`, and a
# password holding one of those characters would have been cut or rewritten
# the same way without a word.
#
# The batch file does nothing but start the Python that ships with the CLI, so
# this function starts that Python itself. PowerShell passes arguments to a
# program (not a batch file) with ordinary quoting, and every `az` call in the
# deploy scripts gets that without a change at its call site.
#
# Where the bundled Python is not found (az installed another way, a shell
# that is not on Windows) nothing is defined and `az` is the program on PATH,
# as before.
# ============================================================

$azBatch = Get-Command az.cmd -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
if ($azBatch) {
    $azPython = Join-Path (Split-Path -Parent (Split-Path -Parent $azBatch.Source)) 'python.exe'
    if (Test-Path -LiteralPath $azPython) {
        $global:AuthwayAzPython = $azPython
        function global:az {
            # What az.cmd sets before it starts Python.
            $env:AZ_INSTALLER = 'MSI'
            & $global:AuthwayAzPython -IBm azure.cli @args
        }
    }
}
