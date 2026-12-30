fn main() {
    println!("cargo:rerun-if-changed=native/encoder.c");
    if std::env::var("CARGO_CFG_TARGET_OS").as_deref() != Ok("linux") {
        return;
    }
    cc::Build::new()
        .file("native/encoder.c")
        .compile("desk_encoder");
    println!("cargo:rustc-link-lib=x264");
    println!("cargo:rustc-link-lib=yuv");
}
