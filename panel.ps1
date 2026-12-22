param([int]$OwnerID, [switch]$SmokeTest)
$ErrorActionPreference='Stop'
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
Add-Type -AssemblyName PresentationFramework
$catalog=Get-Content -LiteralPath (Join-Path $PSScriptRoot 'catalog.json') -Raw -Encoding UTF8 | ConvertFrom-Json
$groups=$catalog | Group-Object character | Sort-Object Name
$settings=Join-Path $PSScriptRoot 'voices.json'
if($SmokeTest){$settings=Join-Path $PSScriptRoot ('test-'+[guid]::NewGuid().ToString()+'.json')}
$prefs=@{}
if(Test-Path -LiteralPath $settings){
 $saved=Get-Content -LiteralPath $settings -Raw -Encoding UTF8 | ConvertFrom-Json
 foreach($prop in $saved.psobject.Properties){$prefs[$prop.Name]=[bool]$prop.Value}
}
[xml]$layout=@'
<Window xmlns="http://schemas.microsoft.com/winfx/2006/xaml/presentation" Title="PetitVoice 0.1.0 Alpha" Width="470" Height="425" MinWidth="390" MinHeight="330" WindowStartupLocation="CenterScreen" Background="#F4F6F9" FontFamily="Segoe UI" Foreground="#182D38">
 <Grid Margin="20,16">
 <Grid.RowDefinitions><RowDefinition Height="Auto"/><RowDefinition/><RowDefinition Height="Auto"/></Grid.RowDefinitions>
 <DockPanel Margin="0,0,0,16"><TextBlock Text="Petit Voice" FontSize="25" FontWeight="SemiBold"/><TextBlock Name="Count" Foreground="#166B60" VerticalAlignment="Center" HorizontalAlignment="Right" FontSize="14"/></DockPanel>
 <TabControl Name="Tabs" Grid.Row="1" BorderBrush="#DBE3E9" Background="White" Padding="10">
 <TabItem Header="Герои" Padding="17,7" FontSize="15">
 <ScrollViewer VerticalScrollBarVisibility="Auto"><StackPanel Name="Heroes"/></ScrollViewer>
 </TabItem>
 <TabItem Header="Логи" Padding="17,7" FontSize="15">
 <Grid><Grid.RowDefinitions><RowDefinition Height="Auto"/><RowDefinition/></Grid.RowDefinitions>
 <CheckBox Name="Follow" Content="Обновлять и прокручивать журнал" IsChecked="True" Margin="4,2,0,10" FontSize="13"/>
 <TextBox Name="Events" Grid.Row="1" Background="#142732" Foreground="#DAF6EE" Padding="8" BorderThickness="0" FontFamily="Consolas" FontSize="12" TextWrapping="Wrap" IsReadOnly="True" VerticalScrollBarVisibility="Auto"/>
 </Grid></TabItem>
 <TabItem Header="Звездокад" Padding="14,7" FontSize="15">
 <ScrollViewer VerticalScrollBarVisibility="Auto"><StackPanel>
 <TextBlock Text="На кухне список откроется сам. F6 — показать или скрыть, F7 — считать заказы." Foreground="#166B60" FontSize="13" TextWrapping="Wrap"/>
 <TextBlock Name="Orders" Margin="0,10" TextWrapping="Wrap" FontSize="14"/>
 </StackPanel></ScrollViewer></TabItem>
 </TabControl>
 <TextBlock Grid.Row="2" Margin="0,12,0,0" FontSize="13" Foreground="#496476" Text="F8   Пауза / продолжить       F9   Повторить реплику"/>
 </Grid>
</Window>
'@
$win=[Windows.Markup.XamlReader]::Load([Xml.XmlNodeReader]::new($layout))
foreach($name in 'Count','Heroes','Tabs','Events','Follow'){Set-Variable -Name $name -Value ($win.FindName($name))}
function Send-VoiceChoice($box){
 $prefs[$box.Tag]=[bool]$box.IsChecked
 [Console]::WriteLine((@{name=$box.Tag;enabled=[bool]$box.IsChecked}|ConvertTo-Json -Compress))
 $Count.Text="Включено  $(@($Heroes.Children | Where-Object IsChecked).Count) из $($groups.Count)"
}
foreach($group in $groups){
 $box=[Windows.Controls.CheckBox]::new()
 $box.Tag=$group.Name
 $box.Content=$group.Name
 $box.FontSize=18
 $box.Padding='10,0,0,0'
 $box.VerticalContentAlignment='Center'
 $box.Margin='12,12,0,12'
 $box.IsChecked=(!$prefs.ContainsKey($group.Name) -or $prefs[$group.Name])
 $box.Add_Click({
  Send-VoiceChoice $this
  if($settings){
   try{[IO.File]::WriteAllText($settings,($prefs|ConvertTo-Json),[Text.UTF8Encoding]::new($false))}
   catch{$Count.Text='Не удалось сохранить выбор'}
  }
 })
 [void]$Heroes.Children.Add($box)
 Send-VoiceChoice $box
}
$logPath=Join-Path $PSScriptRoot 'logs/current.jsonl'
$script:lastLength=-1
function Update-LogView {
 if($Tabs.SelectedIndex -ne 1 -or !(Test-Path -LiteralPath $logPath)){return}
 try{
  $length=(Get-Item -LiteralPath $logPath).Length
  if($length -eq $script:lastLength -or !$Follow.IsChecked){return}
  $lines=Get-Content -LiteralPath $logPath -Encoding UTF8 -Tail 100
  $pretty=foreach($line in $lines){
   try{
    $item=$line|ConvertFrom-Json
    $stamp=([datetimeoffset]::Parse($item.time)).ToLocalTime().ToString('HH:mm:ss')
    $detail=($item.psobject.Properties | Where-Object Name -NotIn 'time','event','level','pid','version' | ForEach-Object {"$($_.Name)=$($_.Value)"}) -join '  '
    "$stamp  [$($item.level)] $($item.event)  $detail"
   }catch{$line}
  }
  $Events.Text=$pretty -join [Environment]::NewLine
  $Events.ScrollToEnd()
  $script:lastLength=$length
 }catch{$Events.Text='Ожидаем журнал…'}
}
$orderFile=Join-Path $PSScriptRoot 'orders.txt'
$showFile=Join-Path $PSScriptRoot 'orders.visible'
$orders=$win.FindName('Orders')
Add-Type -TypeDefinition @"
using System;
using System.Text;
using System.Runtime.InteropServices;
public static class HintNative {
 [StructLayout(LayoutKind.Sequential)] struct Rect {public int left,top,right,bottom;}
 [DllImport("user32.dll")] static extern IntPtr GetForegroundWindow();
 [DllImport("user32.dll",CharSet=CharSet.Unicode)] static extern int GetWindowText(IntPtr h,StringBuilder name,int max);
 [DllImport("user32.dll")] static extern bool GetWindowRect(IntPtr h,out Rect r);
 [DllImport("user32.dll")] static extern int GetWindowLong(IntPtr h,int index);
 [DllImport("user32.dll")] static extern int SetWindowLong(IntPtr h,int index,int val);
 [DllImport("user32.dll")] static extern bool SetWindowPos(IntPtr h,IntPtr after,int x,int y,int w,int height,uint flags);
 public static bool Raise(IntPtr h){
  IntPtr game=GetForegroundWindow(); var name=new StringBuilder(128);
  GetWindowText(game,name,128);
  Rect r,b;
  if(name.ToString()!="PetitPlanet"||!GetWindowRect(game,out r)||!GetWindowRect(h,out b))return false;
  int style=GetWindowLong(h,-20);
  int target=style|0x08000000|0x20|0x80|0x80000;
  if(style!=target)SetWindowLong(h,-20,target);
  return SetWindowPos(h,new IntPtr(-1),Math.Max(r.left,r.right-(b.right-b.left)-20),r.top+(r.bottom-r.top)/10,0,0,0x11);
 }
}
"@
$hint=[Windows.Window]::new()
$hint.WindowStyle='None'
$hint.AllowsTransparency=$true
$hint.Opacity=0.94
$hint.ShowActivated=$false
$hint.ShowInTaskbar=$false
$hint.Topmost=$true
$hint.SizeToContent='Height'
$hint.Width=335
$hint.Left=16
$hint.Top=60
$hint.Background='#142732'
$hintText=[Windows.Controls.TextBlock]::new()
$hintText.Foreground='#DAF6EE'
$hintText.FontSize=15
$hintText.TextWrapping='Wrap'
$hintText.Margin='16'
$hint.Content=$hintText
function Update-Orders {
 try {
 $msg='Открой Звездокад и нажми F7, чтобы запомнить блюда.'
 if(Test-Path -LiteralPath $orderFile){$msg=[IO.File]::ReadAllText($orderFile)}
 $orders.Text=$msg
 $hintText.Text=$msg
 if(Test-Path -LiteralPath $showFile){if(!$hint.IsVisible){$hint.Show()}
 $handle=[Windows.Interop.WindowInteropHelper]::new($hint).Handle
 if(![HintNative]::Raise($handle)){$hint.Hide()}}elseif($hint.IsVisible){$hint.Hide()}
 } catch { [Console]::Error.WriteLine($_.Exception.Message); $hint.Hide() }
}
$win.Add_Closed({$hint.Close()})
$timer=[Windows.Threading.DispatcherTimer]::new()
$timer.Interval=[TimeSpan]::FromMilliseconds(160)
$timer.Add_Tick({
 Update-Orders
 if($OwnerID -and !(Get-Process -Id $OwnerID -ErrorAction SilentlyContinue)){$win.Close();return}
 Update-LogView
})
$Tabs.Add_SelectionChanged({Update-LogView})
if($SmokeTest){
 if($Heroes.Children.Count -lt 3){throw 'Missing speakers'}
 $Heroes.Children[0].IsChecked=$false
 $Heroes.Children[0].RaiseEvent([Windows.RoutedEventArgs]::new([Windows.Controls.Primitives.ButtonBase]::ClickEvent))
 $testSettings=Get-Content -LiteralPath $settings -Encoding UTF8 -Raw | ConvertFrom-Json
 if($testSettings.psobject.Properties[$Heroes.Children[0].Tag].Value -ne $false -or !$testSettings.Мобай -or !$testSettings.Эльзасани){throw 'Settings did not persist'}
 Remove-Item -LiteralPath $settings
 $Tabs.SelectedIndex=1
 Update-LogView
 if(((Test-Path $logPath) -and !$Events.Text) -or $prefs[$Heroes.Children[0].Tag]){throw 'UI check failed'}
 Update-Orders
 if(!$orders.Text -or ![Windows.Interop.WindowInteropHelper]::new($hint).EnsureHandle()){throw "Hint failed"}
 $hint.Close()
 exit 0
}
$timer.Start()
[Console]::WriteLine('READY')
[void]$win.ShowDialog()
$timer.Stop()
