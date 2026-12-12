<template>
  <span class="brand-logo" aria-hidden="true" />
</template>

<style scoped>
.brand-logo {
  display: block;
  width: 100%;
  height: 100%;
  background-color: currentColor;
  -webkit-mask-image: url('../../assets/logo.png');
  mask-image: url('../../assets/logo.png');
  -webkit-mask-repeat: no-repeat;
  mask-repeat: no-repeat;
  -webkit-mask-position: center;
  mask-position: center;
  -webkit-mask-size: contain;
  mask-size: contain;
}
</style>
