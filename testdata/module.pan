PVObject_=pvModule
  Version=7.2
  Flags=$00000001

  PVObject_Commercial=pvCommercial
    Comment=Invented for the tests of solarpv-go, no real product
    Manufacturer=Example Modules
    Model=EX-M108
    DataSource=Invented 2026
    YearBeg=2026
    Width=1.130
    Height=1.720
    Depth=0.030
    Weight=24.500
  End of PVObject pvCommercial

  Technol=mtSiMono
  NCelS=54
  NCelP=2
  NDiode=3
  FrontSurface=fsARCoating
  GRef=1000
  TRef=25.0
  PNom=434.0
  BifacialityFactor=0.750
  Isc=14.200
  Voc=38.70
  Imp=13.490
  Vmp=32.18
  muISC=6.40
  muVocSpec=-95.0
  muPmpReq=-0.350
  RShunt=420
  Rp_0=1700
  Rp_Exp=5.50
  RSerie=0.155
  Gamma=1.030
  muGamma=-0.0002
  VMaxIEC=1500
  VMaxUL=1500

  PVObject_IAM=pvIAM
    Flags=$00
    IAMMode=UserProfile
    IAMProfile=TCubicProfile
      NPtsMax=9
      NPtsEff=8
      Mode=3
      Point_1=0.0,1.00000
      Point_2=25.0,1.00000
      Point_3=45.0,0.99500
      Point_4=55.0,0.97500
      Point_5=65.0,0.93000
      Point_6=75.0,0.81000
      Point_7=85.0,0.42000
      Point_8=90.0,0.00000
      Point_9=0.0,0.00000
    End of TCubicProfile
  End of PVObject pvIAM
End of PVObject pvModule
