#include "textflag.h"

// func quant16AVX2(x *float32, q *int16, n int, scale float32, zp int32)
// As in quant, divide in float32, round ties to even and clamp to uint8.
// Center after clamping, without a second pass. n is a multiple of 16.
TEXT ·quant16AVX2(SB), NOSPLIT, $0-32
	MOVQ x+0(FP), SI
	MOVQ q+8(FP), DI
	MOVQ n+16(FP), CX
	VBROADCASTSS scale+24(FP), Y4
	VPBROADCASTD zp+28(FP), Y5
	VPCMPEQD Y6, Y6, Y6
	VPSRLD $24, Y6, Y6
	VPXOR Y7, Y7, Y7
qloop:
	VMOVUPS (SI), Y0
	VMOVUPS 32(SI), Y1
	VDIVPS Y4, Y0, Y0
	VDIVPS Y4, Y1, Y1
	VROUNDPS $0, Y0, Y0
	VROUNDPS $0, Y1, Y1
	VCVTTPS2DQ Y0, Y0
	VCVTTPS2DQ Y1, Y1
	VPADDD Y5, Y0, Y0
	VPADDD Y5, Y1, Y1
	VPMAXSD Y7, Y0, Y0
	VPMAXSD Y7, Y1, Y1
	VPMINSD Y6, Y0, Y0
	VPMINSD Y6, Y1, Y1
	VPSUBD Y5, Y0, Y0
	VPSUBD Y5, Y1, Y1
	VPACKSSDW Y1, Y0, Y0
	VPERMQ $0xd8, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ $64, SI
	ADDQ $32, DI
	SUBQ $16, CX
	JNE qloop
	VZEROUPPER
	RET

// Two signed 16-bit activations per lane. Each weight pair serves six
// rows, and each activation pair serves sixteen columns. Multiply-add
// directly into int32 to avoid saturation for the extreme input pairs.
#define ROW(ADDR, LO, HI) \
	VPBROADCASTD ADDR, Y2 \
	; VPMADDWD Y2, Y0, Y3 \
	; VPADDD Y3, LO, LO \
	; VPMADDWD Y2, Y1, Y3 \
	; VPADDD Y3, HI, HI

#define STORE(LO, HI) \
	VCVTDQ2PS LO, LO \
	; VCVTDQ2PS HI, HI \
	; VMULPS Y0, LO, LO \
	; VMULPS Y1, HI, HI \
	; VMOVUPS LO, (DI) \
	; VMOVUPS HI, 32(DI) \
	; ADDQ AX, DI

// func tileAVX2(x *int16, w *int8, k, n int, scale, out *float32)
// x[6][k] * w[k/2][16][2], stored in out[6][16] with stride n.
TEXT ·tileAVX2(SB), NOSPLIT, $0-48
	MOVQ x+0(FP), SI
	MOVQ w+8(FP), BX
	MOVQ k+16(FP), CX
	LEAQ (CX)(CX*1), DX
	LEAQ (SI)(DX*2), R8
	ADDQ DX, R8
	VPXOR Y4, Y4, Y4
	VPXOR Y5, Y5, Y5
	VPXOR Y6, Y6, Y6
	VPXOR Y7, Y7, Y7
	VPXOR Y8, Y8, Y8
	VPXOR Y9, Y9, Y9
	VPXOR Y10, Y10, Y10
	VPXOR Y11, Y11, Y11
	VPXOR Y12, Y12, Y12
	VPXOR Y13, Y13, Y13
	VPXOR Y14, Y14, Y14
	VPXOR Y15, Y15, Y15
tloop:
	VPMOVSXBW (BX), Y0
	VPMOVSXBW 16(BX), Y1
	ROW((SI), Y4, Y5)
	ROW((SI)(DX*1), Y6, Y7)
	ROW((SI)(DX*2), Y8, Y9)
	ROW((R8), Y10, Y11)
	ROW((R8)(DX*1), Y12, Y13)
	ROW((R8)(DX*2), Y14, Y15)
	ADDQ $4, SI
	ADDQ $4, R8
	ADDQ $32, BX
	SUBQ $2, CX
	JNE tloop
	MOVQ n+24(FP), AX
	SHLQ $2, AX
	MOVQ scale+32(FP), SI
	MOVQ out+40(FP), DI
	VMOVUPS (SI), Y0
	VMOVUPS 32(SI), Y1
	STORE(Y4, Y5)
	STORE(Y6, Y7)
	STORE(Y8, Y9)
	STORE(Y10, Y11)
	STORE(Y12, Y13)
	STORE(Y14, Y15)
	VZEROUPPER
	RET
