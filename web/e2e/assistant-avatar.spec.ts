import { expect, test } from "@playwright/test";
import { build } from "esbuild";
import { resolve } from "node:path";

// The web app does not install Pixi. Bundle the optional public entry in the
// package's own scope without importing the app or loading a character pack.
test("static avatar clips a synthetic layer against a later mask and releases every canvas", async ({
  page,
}) => {
  const result = await build({
    stdin: {
      resolveDir: resolve(
        import.meta.dirname,
        "../../packages/js/design/assistant-runtime",
      ),
      contents: `
      import {renderStaticPose} from "@fpl/assistant-runtime/avatar-static";
      window.exercise=async()=>{
        const source=document.createElement('canvas');
        source.width=source.height=16;
        const context=source.getContext('2d');
        context.fillStyle='#ff0000';
        context.fillRect(0,0,16,16);
        const urls=new Map([['red',source.toDataURL()]]);
        const camera={x:0,y:0,width:1,height:1};
        const uv=[{x:0,y:0},{x:1,y:0},{x:0,y:1}];
        const body={id:"body",assetId:"red",visible:true,opacity:1,uvs:uv,worldVertices:uv,triangles:[0,1,2],maskId:"mask"};
        const mask={...body,id:"mask",visible:false,maskId:null,worldVertices:uv.map(({x,y})=>({x:x/2,y}))};
        const layers=[],images=[];
        const create=document.createElement.bind(document);
        document.createElement=(tag,...args)=>{
          const element=create(tag,...args);
          if(tag==="canvas")layers.push(element);
          return element;
        };
        const Original=window.Image;
        window.Image=class extends Original{constructor(){super();images.push(this)}};
        const released=()=>layers.every(c=>c.width===0&&c.height===0)&&images.every(img=>!img.hasAttribute('src'));
        const draw=(parts,signal)=>renderStaticPose(parts,urls,camera,16,16,signal);
        const data=await draw([body,mask]);
        const image=new Original();
        image.src=data;
        await image.decode();
        context.clearRect(0,0,16,16);
        context.drawImage(image,0,0);
        const sample=x=>Array.from(context.getImageData(x,2,1,1).data);
        const good={inside:sample(2),outside:sample(10),canvases:layers.length,released:released()};
        const cycle=await draw([body,{...mask,maskId:'body'}]).then(()=>false,()=>released());
        const controller=new AbortController();
        const frame=draw([body,mask],controller.signal);
        controller.abort();
        const aborted=await frame.then(()=>false,()=>released());
        urls.set("red","data:image/png;base64,AA");
        const failed=await draw([body,mask]).then(()=>false,()=>released());
        return {good,cycle,aborted,failed};
      };
    `,
    },
    platform: "browser",
    format: "iife",
    write: false,
    bundle: true,
  });
  await page.addScriptTag({ content: result.outputFiles[0].text });
  const actual = await page.evaluate("window.exercise()");
  expect(actual).toEqual({
    good: {
      inside: [255, 0, 0, 255],
      outside: [0, 0, 0, 0],
      canvases: 3,
      released: true,
    },
    cycle: true,
    aborted: true,
    failed: true,
  });
});
