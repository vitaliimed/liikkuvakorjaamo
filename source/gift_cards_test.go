package main

import "testing"

func TestGiftCardEuroInput(t *testing.T) {
 for input,want:=range map[string]int64{"200":20000,"50,50":5050,"0.01":1,"500":50000,"0":0,"500.01":0,"-1":0,"1.001":0} {
  cents,ok:=giftCents(input)
  if ok!=(want>0) || (ok && cents!=want) {t.Errorf("%q: got %d,%v",input,cents,ok)}
 }
}
