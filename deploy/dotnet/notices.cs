#:property PublishAot=false
// Writes the licenses of the NuGet packages a published .NET program carries:
//
//   dotnet run deploy/dotnet/notices.cs -- <program.deps.json> <NuGet package folder> <output file>
//
// The packages are those the program's own deps.json names. A package that
// carries its license text or third-party notices gives those files; one that
// only names its license in the package manifest gives the manifest's copyright
// line and the license's standard text. A license this file has no text for
// stops the build: somebody has to look at it before it is shipped.
using System.Text;
using System.Text.Json;
using System.Xml.Linq;

if (args.Length != 3)
{
    Console.Error.WriteLine("usage: notices.cs <program.deps.json> <NuGet package folder> <output file>");
    return 2;
}

using var deps = JsonDocument.Parse(File.ReadAllText(args[0]));
var packages = deps.RootElement.GetProperty("libraries").EnumerateObject()
    .Where(library => library.Value.GetProperty("type").GetString() == "package")
    .Select(library => library.Name)
    .Order(StringComparer.OrdinalIgnoreCase)
    .ToList();

var list = new StringBuilder();
var licenses = new SortedDictionary<string, string>(StringComparer.Ordinal); // name → text
var files = new Dictionary<string, List<string>>(StringComparer.Ordinal); // text → the packages that carry it
var unknown = new List<string>();

foreach (var package in packages)
{
    var folder = Path.Combine(args[1], package.ToLowerInvariant());
    var manifest = XDocument.Load(Directory.EnumerateFiles(folder, "*.nuspec").Single());
    string? Value(string name) => manifest.Descendants().FirstOrDefault(e => e.Name.LocalName == name)?.Value.Trim();
    var declared = manifest.Descendants().FirstOrDefault(e => e.Name.LocalName == "license");
    var expression = declared?.Attribute("type")?.Value == "expression" ? declared.Value.Trim() : null;

    var carried = Directory.EnumerateFiles(folder)
        .Where(file => Path.GetFileName(file) is var name
            && (name.StartsWith("LICENSE", StringComparison.OrdinalIgnoreCase)
                || name.StartsWith("NOTICE", StringComparison.OrdinalIgnoreCase)
                || name.StartsWith("THIRD-PARTY-NOTICES", StringComparison.OrdinalIgnoreCase)))
        .ToList();
    if (declared?.Attribute("type")?.Value == "file")
    {
        carried.Add(Path.Combine(folder, declared.Value.Trim().Replace('\\', '/')));
    }
    foreach (var file in carried.Select(Path.GetFullPath).Distinct())
    {
        var text = Clean(File.ReadAllText(file));
        if (!files.TryGetValue(text, out var owners)) files[text] = owners = [];
        owners.Add(package);
    }

    if (expression is not null && Standard.Texts.TryGetValue(expression, out var standard))
    {
        licenses[expression] = standard;
    }
    else if (expression is not null || declared?.Attribute("type")?.Value != "file")
    {
        unknown.Add($"{package}: {expression ?? Value("licenseUrl") ?? "no license named"}");
    }

    list.Append(package).Append('\n');
    list.Append("    ").Append(expression ?? "its own license text, below").Append('\n');
    if (Value("copyright") is { Length: > 0 } copyright) list.Append("    ").Append(copyright).Append('\n');
    if (Value("projectUrl") is { Length: > 0 } project) list.Append("    ").Append(project).Append('\n');
}

if (packages.Count == 0 || unknown.Count > 0)
{
    Console.Error.WriteLine(packages.Count == 0
        ? $"{args[0]} names no packages"
        : "packages under a license this build has no text for:\n  " + string.Join("\n  ", unknown));
    return 1;
}

const string Rule = "\n================================================================================\n";
var output = new StringBuilder("This program contains the software below, each under its own license.\n\n").Append(list);
foreach (var (name, text) in licenses) output.Append(Rule).Append(name).Append("\n\n").Append(text).Append('\n');
foreach (var (text, owners) in files.OrderBy(f => f.Value[0], StringComparer.OrdinalIgnoreCase))
{
    output.Append(Rule).Append("Carried by ").AppendJoin(", ", owners.Distinct()).Append("\n\n").Append(text).Append('\n');
}
Directory.CreateDirectory(Path.GetDirectoryName(Path.GetFullPath(args[2]))!);
File.WriteAllText(args[2], output.ToString());
Console.WriteLine($"{packages.Count} packages, {licenses.Count} licenses, {files.Count} carried texts");
return 0;

static string Clean(string text) => text.Replace("\r\n", "\n").Trim();

/// <summary>Standard texts by SPDX identifier. The copyright lines are the packages' own, in the list.</summary>
static class Standard
{
    public static readonly Dictionary<string, string> Texts = new(StringComparer.Ordinal)
    {
        ["MIT"] = """
            Permission is hereby granted, free of charge, to any person obtaining a copy
            of this software and associated documentation files (the "Software"), to deal
            in the Software without restriction, including without limitation the rights
            to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
            copies of the Software, and to permit persons to whom the Software is
            furnished to do so, subject to the following conditions:

            The above copyright notice and this permission notice shall be included in all
            copies or substantial portions of the Software.

            THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
            IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
            FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
            AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
            LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
            OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
            SOFTWARE.
            """,
        ["BSD-3-Clause"] = """
            Redistribution and use in source and binary forms, with or without
            modification, are permitted provided that the following conditions are met:

            1. Redistributions of source code must retain the above copyright notice, this
               list of conditions and the following disclaimer.

            2. Redistributions in binary form must reproduce the above copyright notice,
               this list of conditions and the following disclaimer in the documentation
               and/or other materials provided with the distribution.

            3. Neither the name of the copyright holder nor the names of its contributors
               may be used to endorse or promote products derived from this software
               without specific prior written permission.

            THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
            AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
            IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
            DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
            FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
            DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
            SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
            CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
            OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
            OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
            """,
        ["PostgreSQL"] = """
            Permission to use, copy, modify, and distribute this software and its
            documentation for any purpose, without fee, and without a written agreement is
            hereby granted, provided that the above copyright notice and this paragraph
            and the following two paragraphs appear in all copies.

            IN NO EVENT SHALL THE COPYRIGHT HOLDER BE LIABLE TO ANY PARTY FOR DIRECT,
            INDIRECT, SPECIAL, INCIDENTAL, OR CONSEQUENTIAL DAMAGES, INCLUDING LOST
            PROFITS, ARISING OUT OF THE USE OF THIS SOFTWARE AND ITS DOCUMENTATION, EVEN
            IF THE COPYRIGHT HOLDER HAS BEEN ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

            THE COPYRIGHT HOLDER SPECIFICALLY DISCLAIMS ANY WARRANTIES, INCLUDING, BUT NOT
            LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A
            PARTICULAR PURPOSE. THE SOFTWARE PROVIDED HEREUNDER IS ON AN "AS IS" BASIS,
            AND THE COPYRIGHT HOLDER HAS NO OBLIGATIONS TO PROVIDE MAINTENANCE, SUPPORT,
            UPDATES, ENHANCEMENTS, OR MODIFICATIONS.
            """,
        ["Apache-2.0"] = "The text of the Apache License, Version 2.0, is in the file LICENSE beside this one.",
    };
}
