$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Runtime.WindowsRuntime
[Windows.Storage.StorageFile,Windows.Storage,ContentType=WindowsRuntime] | Out-Null
[Windows.Storage.Streams.IRandomAccessStream,Windows.Storage.Streams,ContentType=WindowsRuntime] | Out-Null
[Windows.Storage.Streams.InMemoryRandomAccessStream,Windows.Storage.Streams,ContentType=WindowsRuntime] | Out-Null
[Windows.Storage.Streams.DataWriter,Windows.Storage.Streams,ContentType=WindowsRuntime] | Out-Null
[Windows.Graphics.Imaging.BitmapDecoder,Windows.Graphics.Imaging,ContentType=WindowsRuntime] | Out-Null
[Windows.Graphics.Imaging.SoftwareBitmap,Windows.Graphics.Imaging,ContentType=WindowsRuntime] | Out-Null
[Windows.Media.Ocr.OcrEngine,Windows.Media.Ocr,ContentType=WindowsRuntime] | Out-Null
[Windows.Media.Ocr.OcrResult,Windows.Media.Ocr,ContentType=WindowsRuntime] | Out-Null
[Windows.Globalization.Language,Windows.Globalization,ContentType=WindowsRuntime] | Out-Null
$script:asTaskMethod = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
    $_.Name -eq 'AsTask' -and $_.IsGenericMethod -and $_.GetParameters().Count -eq 1 -and
    $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1'
} | Select-Object -First 1
function Wait-WinRT($Operation, [Type]$ResultType) {
    $method = $script:asTaskMethod.MakeGenericMethod($ResultType)
    $task = $method.Invoke($null, @($Operation))
    $task.Wait()
    return $task.Result
}
$language = New-Object Windows.Globalization.Language('ru')
$engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($language)
if ($null -eq $engine) { throw 'Russian Windows OCR recognizer is not installed.' }

[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
[Console]::InputEncoding = New-Object System.Text.UTF8Encoding($false)
[Console]::WriteLine("READY")

while ($null -ne ($line = [Console]::ReadLine())) {
 try {
  $ImagePath = ConvertFrom-Json $line
  # Decode an in-memory copy: BitmapDecoder may retain a file mapping even
  # after the source stream is disposed. Never give it the capture file.
  $bytes = [System.IO.File]::ReadAllBytes($ImagePath)
  $stream = New-Object Windows.Storage.Streams.InMemoryRandomAccessStream
  $writer = New-Object Windows.Storage.Streams.DataWriter($stream)
  try {
   $writer.WriteBytes($bytes)
   $null = Wait-WinRT ($writer.StoreAsync()) ([System.UInt32])
   $null = $writer.DetachStream()
  } finally { $writer.Dispose() }
  $stream.Seek(0)
  try {
   $decoder = Wait-WinRT ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($stream)) ([Windows.Graphics.Imaging.BitmapDecoder])
   $bitmap = Wait-WinRT ($decoder.GetSoftwareBitmapAsync()) ([Windows.Graphics.Imaging.SoftwareBitmap])
   try {
    $result = Wait-WinRT ($engine.RecognizeAsync($bitmap)) ([Windows.Media.Ocr.OcrResult])
    # Windows OCR may split a paragraph into columns around coloured words.
    # Reconstruct physical rows from word rectangles, then read left to right.
    $words = @($result.Lines | ForEach-Object { $_.Words } | ForEach-Object {
      [PSCustomObject]@{text=$_.Text; x=$_.BoundingRect.X; w=$_.BoundingRect.Width;
        cy=($_.BoundingRect.Y + $_.BoundingRect.Height/2); h=$_.BoundingRect.Height}
    })
    $rows = New-Object System.Collections.ArrayList
    if ($words.Count -gt 0) {
      $heights = @($words | ForEach-Object {$_.h} | Sort-Object)
      $tolerance = [Math]::Max(4, $heights[[int]($heights.Count/2)] * 0.6)
      foreach ($word in ($words | Sort-Object cy,x)) {
        $row = $null
        foreach ($candidate in $rows) {
          if ([Math]::Abs($word.cy-$candidate.cy) -le $tolerance) {$row=$candidate;break}
        }
        if ($null -eq $row) {
          $row = [PSCustomObject]@{cy=$word.cy;words=(New-Object System.Collections.ArrayList)}
          $null=$rows.Add($row)
        }
        $null=$row.words.Add($word)
      }
    }
    $ordered = @($rows | Sort-Object cy | ForEach-Object {
      ($_.words | Sort-Object x | ForEach-Object {$_.text}) -join ' '
    })
    $record = @{text=($ordered -join ' ');error='';layout='word_rows_v1'}
    if ([IO.Path]::GetFileName($ImagePath) -eq 'board.png' -or $record.text -match 'Заказчик:|Заказ с неизвестной планеты') {$record.words=$words}
   } finally { $bitmap.Dispose() }
  } finally { $decoder = $null; $stream.Dispose() }
  [Console]::WriteLine(($record | ConvertTo-Json -Depth 4 -Compress))
 } catch {
  [Console]::WriteLine((@{text='';error=$_.Exception.Message} | ConvertTo-Json -Compress))
 }
}
