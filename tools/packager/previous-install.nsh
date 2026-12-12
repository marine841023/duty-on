; Input: candidate path in $R6. Output: first matching install directory in $R9.
; Scratch: $1-$3. No registry or filesystem writes.
Function TryPreviousInstall
  StrCmp $R9 "" 0 done
  StrCpy $2 $R6 2 1
  StrCmp $2 ":\" 0 done
  StrCpy $2 $R6 1 -1
  StrCmp $2 "\" 0 +2
    StrCpy $R6 $R6 -1
  StrLen $2 $R6
  IntCmp $2 3 done done
  GetFullPathName $2 "$R6"
  StrCmp $2 $R6 0 done
  StrCpy $1 $R6
  System::Call 'kernel32::GetFileAttributesW(w r1)i.r2'
  IntCmp $2 -1 done
  IntOp $3 $2 & 0x410 ; directory, but not a reparse point
  IntCmp $3 0x10 0 done done
  !macro CheckProductMarker filename
    StrCpy $1 "$R6\${filename}"
    System::Call 'kernel32::GetFileAttributesW(w r1)i.r2'
    ${If} $2 != -1
      IntOp $3 $2 & 0x410
      ${If} $3 == 0
        StrCpy $R9 $R6
        Return
      ${EndIf}
    ${EndIf}
  !macroend
  !insertmacro CheckProductMarker "dutyon-pet.exe"
  !insertmacro CheckProductMarker "duty-on.exe"
  !insertmacro CheckProductMarker "TraePet.exe"
  done:
FunctionEnd

!macro TryOldRoot root
  StrCpy $R6 "${root}"
  Call TryPreviousInstall
!macroend
