$ErrorActionPreference='Stop'
Set-Location $PSScriptRoot
if (!(Test-Path data/catalog.json)){
 $zip=Join-Path $env:TEMP ("pv-"+[guid]::NewGuid()+".zip")
 try{
  Invoke-WebRequest 'https://github.com/vetrojet/PetitVoice/releases/download/v0.1.0-alpha.1/app.zip' -OutFile $zip
  if((Get-FileHash $zip).Hash -ne '9c8d64adee27b7713f04be7bf9ded0aaa196dac1d69bb7abc63a10bd7b403f08'){throw 'Catalog checksum mismatch'}
  Add-Type -AssemblyName System.IO.Compression.FileSystem
  $archive=[IO.Compression.ZipFile]::OpenRead($zip)
  try{[IO.Compression.ZipFileExtensions]::ExtractToFile($archive.GetEntry('catalog.json'),(Join-Path $PSScriptRoot 'data/catalog.json'))}finally{$archive.Dispose()}
 }finally{if(Test-Path $zip){Remove-Item -LiteralPath $zip}}
}
go build -trimpath -ldflags '-H=windowsgui' -o PetitVoice.exe .
if($LASTEXITCODE){throw 'Build failed'}
